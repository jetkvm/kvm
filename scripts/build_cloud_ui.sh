#!/bin/bash
set -e

SCRIPT_PATH=$(dirname "$(realpath "${BASH_SOURCE[0]}")")
source "${SCRIPT_PATH}/build_utils.sh"

VERSION=
OUT_DIR=bin

while [[ $# -gt 0 ]]; do
  case $1 in
    -v|--version) VERSION="$2"; shift 2 ;;
    -o|--out-dir) OUT_DIR="$2"; shift 2 ;;
    --help)
      echo "Usage: $0 -v VERSION [-o OUTDIR]"
      echo "  -v VERSION  Version to build (required)"
      echo "  -o OUTDIR   Directory for the tarball and its .sha256 file (default: bin)"
      exit 0 ;;
    *) echo "Unknown option: $1"; exit 1 ;;
  esac
done

[ -z "$VERSION" ] && { msg_err "Version required. Use -v VERSION"; exit 1; }

mkdir -p "$OUT_DIR"
OUT_DIR=$(realpath "$OUT_DIR")
ARCHIVE=jetkvm-cloud-ui-${VERSION}.tar.gz
BUILD_DIR=dist/selfhost

rm -f "${OUT_DIR}/${ARCHIVE}.sha256"

cd ui
npm ci

msg_info "Building self-hosted cloud app /v/${VERSION}/..."
# VITE_CLOUD_API is empty, so the UI calls the server that serves it.
VITE_CLOUD_API='' VITE_CLOUD_ENABLE_VERSIONED_UI=true \
  npm run build:prod -- --base="/v/${VERSION}/" --outDir "${BUILD_DIR}"

# COPYFILE_DISABLE stops the macOS tar from adding ._ files.
(cd "${BUILD_DIR}" && COPYFILE_DISABLE=1 tar -czf "${OUT_DIR}/${ARCHIVE}.tmp" -- *)
cd "$OUT_DIR"
mv "${ARCHIVE}.tmp" "${ARCHIVE}"
shasum -a 256 "${ARCHIVE}" > "${ARCHIVE}.sha256.tmp"
mv "${ARCHIVE}.sha256.tmp" "${ARCHIVE}.sha256"

msg_ok "Built ${OUT_DIR}/${ARCHIVE}"
