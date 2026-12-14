package location_test

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
)

const metadataMarker = "\xab\xcd\xefMaxMind.com"

func syntheticMMDB(tb testing.TB, c coreCase) []byte {
	tb.Helper()
	nodes := [][2]int{{}}
	var data []byte
	for _, cidr := range slices.Sorted(maps.Keys(c.Entries)) {
		prefix, err := netip.ParsePrefix(cidr)
		if err != nil {
			tb.Fatal(err)
		}
		ip, bits := prefix.Addr().As16(), prefix.Bits()
		if prefix.Addr().Is4() {
			// MMDB stores IPv4 records below 96 zero bits in the IPv6 tree.
			ip[10], ip[11] = 0, 0
			bits += 96
		}
		node := 0
		for i := range bits {
			bit := (ip[i/8] >> (7 - i%8)) & 1
			child := nodes[node][bit]
			if i == bits-1 {
				if child != 0 {
					tb.Fatalf("overlapping synthetic subnet %s", cidr)
				}
				nodes[node][bit] = -len(data) - 1
				data = appendMMDBValue(tb, data, c.Entries[cidr])
				break
			}
			if child < 0 {
				tb.Fatalf("overlapping synthetic subnet %s", cidr)
			}
			if child == 0 {
				child = len(nodes)
				nodes[node][bit] = child
				nodes = append(nodes, [2]int{})
			}
			node = child
		}
	}
	var db []byte
	for _, pair := range nodes {
		for _, val := range pair {
			switch {
			case val < 0:
				val = len(nodes) + 16 + (-val - 1)
			case val == 0:
				val = len(nodes)
			}
			db = append(db, byte(val>>16), byte(val>>8), byte(val))
		}
	}
	db = append(db, make([]byte, 16)...)
	db = append(db, data...)
	db = append(db, metadataMarker...)
	uintValue := func(kind string, value int) map[string]any {
		return map[string]any{"__type": kind, "value": json.Number(strconv.Itoa(value))}
	}
	languages := make([]any, len(c.DBLanguages))
	for i, lang := range c.DBLanguages {
		languages[i] = lang
	}
	return appendMMDBValue(tb, db, map[string]any{
		"binary_format_major_version": uintValue("uint16", 2),
		"binary_format_minor_version": uintValue("uint16", 0),
		"build_epoch":                 uintValue("uint64", 1700000000),
		"database_type":               c.DatabaseType,
		"description":                 map[string]any{"en": "Synthetic documentation-range test database"},
		"ip_version":                  uintValue("uint16", 6),
		"languages":                   languages,
		"node_count":                  uintValue("uint32", len(nodes)),
		"record_size":                 uintValue("uint16", 24),
	})
}

func appendMMDBValue(tb testing.TB, dst []byte, value any) []byte {
	tb.Helper()
	switch v := value.(type) {
	case string:
		return append(mmdbControl(dst, 2, len(v)), v...)
	case []any:
		dst = mmdbControl(dst, 11, len(v))
		for _, item := range v {
			dst = appendMMDBValue(tb, dst, item)
		}
		return dst
	case map[string]any:
		if kind, typed := v["__type"].(string); typed {
			n, err := strconv.ParseFloat(fmt.Sprint(v["value"]), 64)
			if err != nil {
				tb.Fatal(err)
			}
			switch kind {
			case "double":
				return binary.BigEndian.AppendUint64(mmdbControl(dst, 3, 8), math.Float64bits(n))
			case "uint16":
				return appendMMDBUint(dst, 5, uint64(n))
			case "uint32":
				return appendMMDBUint(dst, 6, uint64(n))
			case "uint64":
				return appendMMDBUint(dst, 9, uint64(n))
			default:
				tb.Fatalf("unknown synthetic MMDB type %q", kind)
			}
		}
		dst = mmdbControl(dst, 7, len(v))
		for _, key := range slices.Sorted(maps.Keys(v)) {
			dst = appendMMDBValue(tb, dst, key)
			dst = appendMMDBValue(tb, dst, v[key])
		}
		return dst
	default:
		tb.Fatalf("unexpected synthetic MMDB value %T", v)
	}
	return nil
}

func mmdbControl(dst []byte, kind, size int) []byte {
	first := byte(kind << 5)
	if kind > 7 {
		first = 0
	}
	dst = append(dst, first|byte(min(size, 29)))
	if kind > 7 {
		dst = append(dst, byte(kind-7))
	}
	if size >= 285 {
		index := len(dst) - 1
		if kind > 7 {
			index--
		}
		dst[index] = first | 30
		return binary.BigEndian.AppendUint16(dst, uint16(size-285))
	}
	if size >= 29 {
		dst = append(dst, byte(size-29))
	}
	return dst
}

func appendMMDBUint(dst []byte, kind int, n uint64) []byte {
	var bytes [8]byte
	binary.BigEndian.PutUint64(bytes[:], n)
	start := 0
	for start < len(bytes) && bytes[start] == 0 {
		start++
	}
	return append(mmdbControl(dst, kind, len(bytes)-start), bytes[start:]...)
}

func writeSyntheticMMDB(tb testing.TB, c coreCase) string {
	tb.Helper()
	return writeDatabaseBytes(tb, syntheticMMDB(tb, c))
}

func writeDatabaseBytes(tb testing.TB, body []byte) string {
	tb.Helper()
	filename := filepath.Join(tb.TempDir(), "synthetic.mmdb")
	if err := os.WriteFile(filename, body, 0600); err != nil {
		tb.Fatal(err)
	}
	return filename
}
