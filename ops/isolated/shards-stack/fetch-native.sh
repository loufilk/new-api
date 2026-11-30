#!/usr/bin/env bash
# Optional portable dependencies for Debian 13 amd64 when Docker is unavailable.
# Does not install system packages, alter PATH, start services or reuse old data.
set -euo pipefail
: "${LAB_NATIVE_ROOT:?Set an empty absolute download/build directory}"
[[ $LAB_NATIVE_ROOT = /* && ! -e $LAB_NATIVE_ROOT ]] || { echo 'LAB_NATIVE_ROOT must be new and absolute' >&2; exit 2; }
mkdir -p "$LAB_NATIVE_ROOT/pg19" "$LAB_NATIVE_ROOT/redis8.12"
cd "$LAB_NATIVE_ROOT"
fetch() {
 local url=$1 file=$2 sum=$3
 curl --fail --location --retry 2 --connect-timeout 20 --max-time 240 "$url" -o "$file"
 printf '%s  %s\n' "$sum" "$file" | sha256sum --check
}
fetch https://apt.postgresql.org/pub/repos/apt/pool/main/p/postgresql-19/postgresql-19_19.0-2.pgdg13+1_amd64.deb postgres.deb f50dca08448f9e4a4b3e0d7879f037deb5ef8e0d23bee2c41dff3fc80f3996ae
fetch https://apt.postgresql.org/pub/repos/apt/pool/main/p/postgresql-19/postgresql-client-19_19.0-2.pgdg13+1_amd64.deb client.deb e6958f0e5da21601e6409181a618b402f2c1bbed9cf2e49b0f7cc5b3200b4d8d
fetch https://apt.postgresql.org/pub/repos/apt/pool/main/p/postgresql-19/libpq5_19.0-2.pgdg13+1_amd64.deb libpq.deb 59bbd0c699f9f08567afbfe080d8db70b386a27562e0f3b47a214e7a39ee40ac
fetch https://deb.debian.org/debian/pool/main/libu/liburing/liburing2_2.9-1_amd64.deb liburing.deb 4b589c00c7a51172aace2cb2fb3d3ff32daf86c644023126dcfcaa840cc941ea
for pkg in postgres client libpq liburing; do dpkg-deb -x "$pkg.deb" pg19; done
fetch https://github.com/redis/redis/archive/refs/tags/8.12.0.tar.gz redis.tar.gz 07e2477372566acf587e32c1abc8af088ad901fb2c725388ec9a5bef29c47319
tar xzf redis.tar.gz -C redis8.12 --strip-components=1
make -C redis8.12 -j2 MALLOC=libc BUILD_TLS=no > redis-build.log 2>&1
LD_LIBRARY_PATH="$LAB_NATIVE_ROOT/pg19/usr/lib/x86_64-linux-gnu" "$LAB_NATIVE_ROOT/pg19/usr/lib/postgresql/19/bin/postgres" --version
"$LAB_NATIVE_ROOT/redis8.12/src/redis-server" --version
sha256sum pg19/usr/lib/postgresql/19/bin/postgres redis8.12/src/redis-server > binaries.sha256
printf 'LAB_PG_BIN=%s/pg19/usr/lib/postgresql/19/bin\nLAB_PG_LIB=%s/pg19/usr/lib/x86_64-linux-gnu\nLAB_REDIS_BIN=%s/redis8.12/src\n' "$LAB_NATIVE_ROOT" "$LAB_NATIVE_ROOT" "$LAB_NATIVE_ROOT"
