# Conformance

PHP is the oracle. The pinned PHP project in `php/` runs every case in `cases/` through
`stevebauman/location` v7.8.2 and writes the results to `fixtures/`. The Go tests compare the
package's output with those fixtures.

```text
conformance/
├── cases/       inputs, one case per call or scenario, each with a stable id
├── php/         the Composer project that pins stevebauman/location v7.8.2
├── fixtures/    PHP's output, generated and committed, with provenance
└── generate.sh  the regeneration command named in parity.toml
```

## Fixture count rule

`[fixtures] count` in `parity.toml` is the total number of case entries across all
`conformance/fixtures/*.json` files (`sum(len(doc["cases"]))`).

## Synthetic data policy

- Every IP address in `conformance/cases/` uses RFC 5737 / RFC 3849 documentation ranges only
  (`192.0.2.0/24`, `198.51.100.0/24`, `203.0.113.0/24`, `2001:db8::/32`).
- MaxMind local database cases construct minimal synthetic `.mmdb` databases on the fly from JSON
  definitions in `cases/maxmind.json` via `php/mmdb_builder.php`. No MaxMind GeoLite2 data is
  bundled in this repository.

## Regenerating

Regenerate in the pinned image (`[environment] image` in `parity.toml`), then compare:

```sh
scripts/kit parity regenerate
scripts/kit parity check     # fails if the committed fixtures differ from what PHP generates
```

Never edit a fixture by hand. The `php-parity` skill describes cases, diffs and differences from PHP.
