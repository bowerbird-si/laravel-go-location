package location

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/bowerbird-si/laravel-go-mmdb"
)

// MaxMindConfig corresponds to PHP's location.maxmind settings.
type MaxMindConfig struct {
	LicenseKey       string `json:"-"`
	WebEnabled       bool
	WebUserID        string `json:"-"`
	Locales          []string
	WebHost          string
	WebBaseURL       string
	LocalType        string
	LocalPath        string
	DownloadURL      string
	StorageDisk      StorageDisk
	StoragePath      string
	StorageTTL       time.Duration
	HTTP             HTTPConfig
	MaxArchiveBytes  int64
	MaxDatabaseBytes int64
}

// String describes the MaxMind configuration without credentials.
func (MaxMindConfig) String() string { return "location.MaxMindConfig" }

// GoString describes the MaxMind configuration without credentials.
func (c MaxMindConfig) GoString() string { return c.String() }

// LogValue returns the configuration name for structured logging.
func (c MaxMindConfig) LogValue() slog.Value { return slog.StringValue(c.String()) }

// MarshalJSON encodes a credential-free description of the MaxMind options.
func (c MaxMindConfig) MarshalJSON() ([]byte, error) { return json.Marshal(c.String()) }

// MaxMindDriver corresponds to PHP's Drivers\MaxMind. Configure it before use.
type MaxMindDriver struct{ Config MaxMindConfig }

var _ Updatable = MaxMindDriver{}

// Name returns the PHP MaxMind driver configuration name.
func (MaxMindDriver) Name() string { return "maxmind" }

// String returns the driver name with credentials omitted.
func (d MaxMindDriver) String() string { return d.Name() }

// GoString returns the driver name with credentials omitted.
func (d MaxMindDriver) GoString() string { return d.Name() }

// LogValue returns the driver name for structured logging.
func (d MaxMindDriver) LogValue() slog.Value { return slog.StringValue(d.Name()) }

// MarshalJSON encodes only the driver name.
func (d MaxMindDriver) MarshalJSON() ([]byte, error) { return json.Marshal(d.Name()) }

// NormalizeLocales implements PHP's MaxMind::getLocales. For example, ["de"]
// becomes ["de", "en"]. The input slice is preserved.
func NormalizeLocales(locales []string) []string {
	result := slices.Clone(locales)
	if !slices.Contains(result, "en") {
		result = append(result, "en")
	}
	return result
}

// Lookup resolves an address using PHP's MaxMind City, Country, or GeoIP2 web service.
func (d MaxMindDriver) Lookup(ctx context.Context, req Request) (Position, bool, error) {
	if err := ctx.Err(); err != nil {
		return Position{}, false, err
	}
	ip, err := ValidateIP(req.IP)
	if err != nil {
		return Position{}, false, err
	}
	cfg := d.Config
	locales := NormalizeLocales(cfg.Locales)
	if cfg.WebEnabled {
		return d.lookupWeb(ctx, ip, locales)
	}
	switch cfg.LocalType {
	case "", "city", "country":
	default:
		return Position{}, false, maxMindError(ErrInvalidConfig, "lookup", "local type must be city or country")
	}
	if cfg.LocalPath == "" {
		return Position{}, false, maxMindError(ErrInvalidConfig, "lookup", "local path is required")
	}
	filename := NewLocalMaxMindDatabase(cfg).Path(ctx)
	if err := ctx.Err(); err != nil {
		return Position{}, false, err
	}
	db, err := loadLocalReader(filename, databaseLimit(cfg.MaxDatabaseBytes))
	if err != nil {
		return Position{}, false, err
	}
	return lookupMMDB(db, ip, locales, cfg.LocalType)
}

type maxMindPlace struct {
	Names   map[string]string `json:"names" maxminddb:"names"`
	ISOCode string            `json:"iso_code" maxminddb:"iso_code"`
}

type maxMindRecord struct {
	Country      maxMindPlace   `json:"country" maxminddb:"country"`
	City         maxMindPlace   `json:"city" maxminddb:"city"`
	Subdivisions []maxMindPlace `json:"subdivisions" maxminddb:"subdivisions"`
	Postal       struct {
		Code string `json:"code" maxminddb:"code"`
	} `json:"postal" maxminddb:"postal"`
	Location struct {
		Latitude  *float64 `json:"latitude" maxminddb:"latitude"`
		Longitude *float64 `json:"longitude" maxminddb:"longitude"`
		MetroCode uint16   `json:"metro_code" maxminddb:"metro_code"`
		TimeZone  string   `json:"time_zone" maxminddb:"time_zone"`
	} `json:"location" maxminddb:"location"`
}

func compatibleMMDBType(dbType, localType string) bool {
	if localType == "country" {
		return dbType == "GeoIP2-Country" || dbType == "GeoLite2-Country"
	}
	return dbType == "GeoIP2-City" || dbType == "GeoLite2-City"
}

func lookupMMDB(db *mmdb.Reader, ip netip.Addr, locales []string, localType string) (Position, bool, error) {
	meta, err := db.Metadata()
	if err != nil || !compatibleMMDBType(meta.DatabaseType, localType) {
		return Position{}, false, maxMindError(ErrDatabaseInvalid, "lookup database", "database type does not support configured lookup")
	}
	result, found, err := db.GetAddr(ip)
	if err != nil {
		return Position{}, false, maxMindError(ErrDatabaseInvalid, "lookup database", "")
	}
	if !found {
		return Position{}, false, maxMindError(ErrNotFound, "lookup database", "")
	}
	var record maxMindRecord
	if localType == "country" {
		if country, ok := result.Path("country"); ok && country.Decode(&record.Country) != nil {
			return Position{}, false, maxMindError(ErrDatabaseInvalid, "decode country", "")
		}
	} else if err := result.Decode(&record); err != nil {
		return Position{}, false, maxMindError(ErrDatabaseInvalid, "decode city", "")
	}
	pos := record.position(locales)
	return pos, !pos.IsEmpty(), nil
}

func (r maxMindRecord) position(locales []string) Position {
	name := func(place maxMindPlace) string {
		for _, locale := range locales {
			if value := place.Names[locale]; value != "" {
				return value
			}
		}
		return ""
	}
	pos := Position{
		CountryName: name(r.Country), CountryCode: r.Country.ISOCode, ISOCode: r.Country.ISOCode,
		CityName: name(r.City), PostalCode: r.Postal.Code, ZipCode: r.Postal.Code,
		Timezone: r.Location.TimeZone,
	}
	if len(r.Subdivisions) > 0 {
		region := r.Subdivisions[len(r.Subdivisions)-1]
		pos.RegionCode, pos.RegionName = region.ISOCode, name(region)
	}
	if r.Location.Latitude != nil {
		pos.Latitude = positionString(*r.Location.Latitude)
	}
	if r.Location.Longitude != nil {
		pos.Longitude = positionString(*r.Location.Longitude)
	}
	if r.Location.MetroCode > 0 {
		pos.MetroCode = strconv.FormatUint(uint64(r.Location.MetroCode), 10)
	}
	return pos
}

func (d MaxMindDriver) lookupWeb(ctx context.Context, ip netip.Addr, locales []string) (Position, bool, error) {
	cfg := d.Config
	base := cfg.WebBaseURL
	if base == "" {
		host := cfg.WebHost
		if host == "" {
			host = "geoip.maxmind.com"
		}
		if strings.ContainsAny(host, "/?#@") {
			return Position{}, false, maxMindError(ErrUnsafeURL, "configure web host", "")
		}
		base = "https://" + host
	}
	endpoint, err := endpointURL(base, "/geoip/v2.1/city/"+ip.String(), "", true)
	if err != nil {
		return Position{}, false, err
	}
	body, err := cfg.HTTP.getJSON(ctx, endpoint, d.Name(), url.UserPassword(cfg.WebUserID, cfg.LicenseKey))
	if err != nil {
		return Position{}, false, err
	}
	var record maxMindRecord
	if json.Unmarshal(body, &record) != nil {
		return Position{}, false, maxMindError(errHTTP, "decode web response", "")
	}
	pos := record.position(locales)
	return pos, !pos.IsEmpty(), nil
}

// Update implements PHP's MaxMind::update by downloading, validating and installing a database.
func (d MaxMindDriver) Update(ctx context.Context) error {
	cfg := d.Config
	if cfg.LocalPath == "" {
		return maxMindError(ErrInvalidConfig, "update", "local path is required")
	}
	downloadURL := cfg.DownloadURL
	if downloadURL == "" {
		downloadURL = "https://download.maxmind.com/app/geoip_download_by_token?edition_id=GeoLite2-City&license_key={key}&suffix=tar.gz"
	}
	endpoint, err := validateEndpoint(strings.ReplaceAll(downloadURL, "{key}", url.QueryEscape(cfg.LicenseKey)), true)
	if err != nil {
		return err
	}
	db := NewLocalMaxMindDatabase(cfg)
	if err := os.MkdirAll(db.Directory(), 0700); err != nil {
		return maxMindError(ErrDatabaseInvalid, "create database directory", "")
	}
	resp, err := d.download(ctx, endpoint, downloadURL)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	archiveLimit := cfg.MaxArchiveBytes
	if archiveLimit <= 0 {
		archiveLimit = 256 << 20
	}
	if resp.ContentLength > archiveLimit {
		return maxMindError(ErrResponseTooLarge, "download", "")
	}
	src := &io.LimitedReader{R: resp.Body, N: limitPlusOne(archiveLimit)}
	temp, err := os.CreateTemp(db.Directory(), ".maxmind-update-*")
	if err != nil {
		return maxMindError(ErrDatabaseInvalid, "create update file", "")
	}
	defer os.Remove(temp.Name())
	extractErr := extractMMDBArchive(ctx, src, temp, db.maxBytes)
	closeErr := temp.Close()
	if src.N == 0 && archiveLimit < math.MaxInt64 {
		return maxMindError(ErrResponseTooLarge, "download", "")
	}
	if extractErr != nil {
		return extractErr
	}
	if closeErr != nil {
		return maxMindError(ErrDatabaseInvalid, "close update file", "")
	}
	return db.Install(ctx, temp.Name())
}

// MaxMind's download endpoint redirects once to a presigned HTTPS URL.
func (d MaxMindDriver) download(ctx context.Context, endpoint *url.URL, template string) (*http.Response, error) {
	resp, err := d.Config.HTTP.request(ctx, endpoint.String(), d.Name(), "", nil)
	if err != nil {
		return nil, err
	}
	switch resp.StatusCode {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
	default:
		return checkHTTPStatus(resp, d.Name())
	}
	location := resp.Header.Get("Location")
	// Bound the drain even when the redirect body is unexpectedly large.
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 2048))
	_ = resp.Body.Close()

	ref, err := url.Parse(location)
	if err != nil || location == "" || endpoint.Scheme != "https" {
		return nil, maxMindError(ErrUnsafeURL, "resolve download redirect", "")
	}
	base := *endpoint
	base.RawQuery, base.ForceQuery = "", false
	target := base.ResolveReference(ref)
	if strings.Contains(template, "{key}") {
		// A relative redirect can inherit part of the credential-bearing path.
		unexpanded, err := url.Parse(template)
		if err != nil || unexpanded.ResolveReference(ref).EscapedPath() != target.EscapedPath() {
			return nil, maxMindError(ErrUnsafeURL, "resolve download redirect", "")
		}
	}
	if d.Config.LicenseKey != "" && urlContainsSecret(target, d.Config.LicenseKey) {
		return nil, maxMindError(ErrUnsafeURL, "resolve download redirect", "")
	}
	safe, err := validateEndpoint(target.String(), true)
	if err != nil {
		return nil, err
	}
	return d.Config.HTTP.get(ctx, safe.String(), d.Name(), "", nil)
}

func urlContainsSecret(u *url.URL, secret string) bool {
	if secret == "" || u == nil {
		return false
	}
	needles := []string{secret, url.QueryEscape(secret), url.PathEscape(secret)}
	haystacks := []string{u.String(), u.Path, u.RawPath, u.RawQuery}
	if decoded, err := url.QueryUnescape(u.RawQuery); err == nil {
		haystacks = append(haystacks, decoded)
	}
	if decoded, err := url.PathUnescape(u.EscapedPath()); err == nil {
		haystacks = append(haystacks, decoded)
	}
	for _, hay := range haystacks {
		for _, needle := range needles {
			if needle != "" && strings.Contains(hay, needle) {
				return true
			}
		}
	}
	return false
}

func extractMMDBArchive(ctx context.Context, src io.Reader, dst io.Writer, maxBytes int64) error {
	const tarOverhead = 1 << 20
	expanded := min(maxBytes, math.MaxInt64-tarOverhead-1) + tarOverhead
	input := bufio.NewReader(contextReader{ctx, src})
	stream, err := gzip.NewReader(input)
	if err != nil {
		return archiveError(err)
	}
	defer stream.Close()
	stream.Multistream(false)

	bounded := &io.LimitedReader{R: stream, N: expanded + 1}
	archive := tar.NewReader(bounded)
	var found bool
	for {
		header, err := archive.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return archiveError(err)
		}
		cleanName := header.Name
		if header.Typeflag == tar.TypeDir {
			if strings.HasPrefix(cleanName, "/") {
				return maxMindError(ErrArchiveInvalid, "extract archive", "unsafe entry")
			}
			cleanName = strings.TrimRight(cleanName, "/")
			if cleanName == "" || cleanName == "." {
				continue
			}
			if !fs.ValidPath(cleanName) || strings.ContainsAny(cleanName, "\\:\x00") {
				return maxMindError(ErrArchiveInvalid, "extract archive", "unsafe entry")
			}
			continue
		}
		if header.Typeflag != tar.TypeReg || cleanName == "." || !fs.ValidPath(cleanName) ||
			strings.ContainsAny(cleanName, "\\:\x00") || header.Size < 0 || header.Size > maxBytes {
			return maxMindError(ErrArchiveInvalid, "extract archive", "unsafe entry")
		}
		if path.Ext(header.Name) != ".mmdb" {
			continue
		}
		if found {
			return maxMindError(ErrArchiveInvalid, "extract archive", "multiple databases")
		}
		if _, err := io.Copy(dst, contextReader{ctx, archive}); err != nil {
			return archiveError(err)
		}
		found = true
	}

	// Consume through the gzip trailer, checking the checksum and bounding padding.
	// tar.Reader can reach EOF at the tar end marker before gzip reaches EOF.
	var padding [4096]byte
	for {
		n, err := bounded.Read(padding[:])
		for _, b := range padding[:n] {
			if b != 0 {
				return maxMindError(ErrArchiveInvalid, "extract archive", "unexpected tar data")
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return archiveError(err)
		}
	}
	if _, err := input.ReadByte(); err != io.EOF {
		return maxMindError(ErrArchiveInvalid, "extract archive", "unexpected gzip data")
	}
	if bounded.N == 0 || !found {
		return maxMindError(ErrArchiveInvalid, "extract archive", "archive exceeds limits or contains no database")
	}
	return nil
}

func archiveError(err error) error {
	kind := httpErrorKind(err)
	if kind != ErrTimeout && kind != context.Canceled {
		kind = ErrArchiveInvalid
	}
	return maxMindError(kind, "extract archive", "")
}

func maxMindError(kind error, op, message string) error {
	return &Error{Kind: kind, Driver: "maxmind", Op: op, Message: message}
}

func databaseLimit(maxBytes int64) int64 {
	if maxBytes <= 0 {
		return 512 << 20
	}
	return maxBytes
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(b)
}
