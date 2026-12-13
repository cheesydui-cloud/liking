#!/usr/bin/env python3
"""Regenerate internal/geoip/country_ipv4.bin.gz.

Data source: DB-IP free country database (CC BY 4.0, https://db-ip.com),
as redistributed by https://github.com/sapics/ip-location-db
(file dbip-country/dbip-country-ipv4.csv). Snapshot used for v0.4.5:
2026-12-13.

Encoding (must match internal/geoip/geoip.go):
  The sorted ranges are expanded into a partition of [0, 2^32): every
  record is (start uint32 BE, country index uint8), where the record's
  range runs until the next record's start. Gaps (private / reserved /
  unallocated space) are records with country index 0 = unknown.
  Country index 0 is unknown; 1..N index into the sorted country list
  printed by this script (paste it into geoip.go's countries array).
  The record stream is gzip-compressed: ~367k records, 1.83 MB raw,
  ~1.1 MB compressed. IPv6 is intentionally not included: the IPv6
  country table is several times larger, and instance addresses in
  practice are IPv4. IPv6 lookups return "" (unknown).

Usage: python3 scripts/gen-geoip.py [path-to-dbip-country-ipv4.csv]
Without an argument the CSV is downloaded to a temp file.
"""
import csv
import gzip
import io
import ipaddress
import struct
import sys
import urllib.request

URL = "https://raw.githubusercontent.com/sapics/ip-location-db/main/dbip-country/dbip-country-ipv4.csv"
OUT = "internal/geoip/country_ipv4.bin.gz"


def main() -> None:
    if len(sys.argv) > 1:
        raw = open(sys.argv[1], "rb").read()
    else:
        raw = urllib.request.urlopen(URL).read()
    rows = []
    for r in csv.reader(io.StringIO(raw.decode())):
        if len(r) < 3:
            continue
        cc = r[2].strip().upper()
        if len(cc) != 2:
            continue
        rows.append((int(ipaddress.IPv4Address(r[0])),
                     int(ipaddress.IPv4Address(r[1])), cc))
    rows.sort()
    countries = sorted({c for _, _, c in rows})
    idx = {c: i + 1 for i, c in enumerate(countries)}
    recs = []
    pos = 0
    for s, e, cc in rows:
        if s > pos:
            recs.append((pos, 0))
        recs.append((s, idx[cc]))
        pos = e + 1
    if pos < 2 ** 32:
        recs.append((pos, 0))
    merged = []
    for s, c in recs:
        if merged and merged[-1][1] == c:
            continue
        merged.append((s, c))
    buf = io.BytesIO()
    for s, c in merged:
        buf.write(struct.pack(">IB", s, c))
    gz = gzip.compress(buf.getvalue(), 9)
    with open(OUT, "wb") as f:
        f.write(gz)
    # The repo carries the table as base64 text so snapshot pushes stay UTF-8.
    import base64
    with open("internal/geoip/country_ipv4.b64", "w") as f:
        f.write(base64.encodebytes(gz).decode())
    print(f"records={len(merged)} countries={len(countries)} -> {OUT} + country_ipv4.b64")
    print("countries array for geoip.go:")
    print(",".join(f'"{c}"' for c in countries))


if __name__ == "__main__":
    main()
