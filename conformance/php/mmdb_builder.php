<?php

// Minimal deterministic MaxMind DB (v2.0, 24-bit record size, IPv6 tree) writer for synthetic
// documentation-range test databases. Never bundles or reads real GeoLite data.

declare(strict_types=1);

final class SyntheticMmdbBuilder
{
    private const METADATA_MARKER = "\xab\xcd\xefMaxMind.com";

    /** @var array<int, array{0: int, 1: int}> */
    private array $nodes = [[0, 0]];

    /** @var array<int, array{node: int, bit: int, payload: array<string, mixed>}> */
    private array $leaves = [];

    /**
     * Insert a CIDR prefix (IPv4 or IPv6) with an associated record map.
     *
     * @param array<string, mixed> $record
     */
    public function insert(string $cidr, array $record): void
    {
        [$ip, $prefixLen] = explode('/', $cidr, 2);
        $prefixLen = (int) $prefixLen;
        $packed = @inet_pton($ip);
        if ($packed === false) {
            throw new InvalidArgumentException("Invalid IP in CIDR: {$cidr}");
        }

        if (strlen($packed) === 4) {
            // MaxMind DB IPv6 trees store IPv4 addresses in the ::/96 subtree (96 leading zero bits).
            $packed = str_repeat("\x00", 12) . $packed;
            $prefixLen += 96;
        }

        $node = 0;
        for ($i = 0; $i < $prefixLen; $i++) {
            $byte = ord($packed[intdiv($i, 8)]);
            $bit = ($byte >> (7 - ($i % 8))) & 1;

            if ($i === $prefixLen - 1) {
                $leafId = count($this->leaves);
                $this->leaves[] = ['node' => $node, 'bit' => $bit, 'payload' => $record];
                // Sentinel negative index -(leafId + 1) resolved after tree size is finalized.
                $this->nodes[$node][$bit] = -($leafId + 1);
                return;
            }

            $next = $this->nodes[$node][$bit];
            if ($next <= 0) {
                $next = count($this->nodes);
                $this->nodes[] = [0, 0];
                $this->nodes[$node][$bit] = $next;
            }
            $node = $next;
        }
    }

    /**
     * Build the complete .mmdb binary bytes.
     *
     * @param string[] $languages
     */
    public function build(string $databaseType, array $languages = ['en']): string
    {
        $nodeCount = count($this->nodes);
        $dataSection = '';
        $leafOffsets = [];

        foreach ($this->leaves as $idx => $leaf) {
            $leafOffsets[$idx] = strlen($dataSection);
            $dataSection .= self::encodeValue($leaf['payload']);
        }

        $tree = '';
        foreach ($this->nodes as $pair) {
            foreach ($pair as $val) {
                if ($val === 0) {
                    $encoded = $nodeCount; // not found
                } elseif ($val < 0) {
                    $leafIdx = (-$val) - 1;
                    $encoded = $nodeCount + 16 + $leafOffsets[$leafIdx];
                } else {
                    $encoded = $val;
                }
                $tree .= chr(($encoded >> 16) & 0xFF)
                    . chr(($encoded >> 8) & 0xFF)
                    . chr($encoded & 0xFF);
            }
        }

        $metadata = [
            'binary_format_major_version' => ['__type' => 'uint16', 'value' => 2],
            'binary_format_minor_version' => ['__type' => 'uint16', 'value' => 0],
            'build_epoch' => ['__type' => 'uint64', 'value' => 1700000000],
            'database_type' => $databaseType,
            'description' => ['en' => 'Synthetic documentation-range test database'],
            'ip_version' => ['__type' => 'uint16', 'value' => 6],
            'languages' => $languages,
            'node_count' => ['__type' => 'uint32', 'value' => $nodeCount],
            'record_size' => ['__type' => 'uint16', 'value' => 24],
        ];

        return $tree . str_repeat("\x00", 16) . $dataSection . self::METADATA_MARKER . self::encodeValue($metadata);
    }

    private static function encodeValue(mixed $value): string
    {
        if (is_array($value) && isset($value['__type'])) {
            return match ($value['__type']) {
                'uint16' => self::encodeUint(5, (int) $value['value']),
                'uint32' => self::encodeUint(6, (int) $value['value']),
                'uint64' => self::encodeUint(9, (int) $value['value'], true),
                'double' => self::encodeDouble((float) $value['value']),
                default => throw new InvalidArgumentException("Unknown typed value: {$value['__type']}"),
            };
        }

        if (is_string($value)) {
            return self::encodeControl(2, strlen($value)) . $value;
        }

        if (is_float($value)) {
            return self::encodeDouble($value);
        }

        if (is_int($value)) {
            return self::encodeUint(6, $value);
        }

        if (is_array($value)) {
            if (array_is_list($value)) {
                // Extended type 11 = array -> type=0, extended=4 (11 - 7)
                $out = self::encodeExtendedControl(11, count($value));
                foreach ($value as $item) {
                    $out .= self::encodeValue($item);
                }
                return $out;
            }

            // Type 7 = map
            ksort($value);
            $out = self::encodeControl(7, count($value));
            foreach ($value as $k => $v) {
                $out .= self::encodeValue((string) $k);
                $out .= self::encodeValue($v);
            }
            return $out;
        }

        throw new InvalidArgumentException('Unsupported MMDB value type: ' . gettype($value));
    }

    private static function encodeDouble(float $value): string
    {
        // Type 3 = double, size = 8
        return self::encodeControl(3, 8) . pack('E', $value);
    }

    private static function encodeUint(int $typeNum, int $value, bool $extended = false): string
    {
        $bytes = '';
        $v = $value;
        while ($v > 0) {
            $bytes = chr($v & 0xFF) . $bytes;
            $v >>= 8;
        }
        $len = strlen($bytes);
        if ($extended) {
            return self::encodeExtendedControl($typeNum, $len) . $bytes;
        }
        return self::encodeControl($typeNum, $len) . $bytes;
    }

    private static function encodeControl(int $typeNum, int $size): string
    {
        if ($size < 29) {
            return chr(($typeNum << 5) | $size);
        }
        if ($size < 285) {
            return chr(($typeNum << 5) | 29) . chr($size - 29);
        }
        $adj = $size - 285;
        return chr(($typeNum << 5) | 30) . chr(($adj >> 8) & 0xFF) . chr($adj & 0xFF);
    }

    private static function encodeExtendedControl(int $typeNum, int $size): string
    {
        $ext = chr($typeNum - 7);
        if ($size < 29) {
            return chr($size) . $ext;
        }
        if ($size < 285) {
            return chr(29) . $ext . chr($size - 29);
        }
        $adj = $size - 285;
        return chr(30) . $ext . chr(($adj >> 8) & 0xFF) . chr($adj & 0xFF);
    }
}
