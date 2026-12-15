#!/bin/bash
set -eo pipefail

SCRIPT_PATH=$(dirname "$(realpath "${BASH_SOURCE[0]}")")
source "${SCRIPT_PATH}/build_utils.sh"

OUT_DIR=bin/cloud-ui
WORK_DIR=
FORCE=false
UPLOAD=false
VERSIONS=()

while [[ $# -gt 0 ]]; do
  case $1 in
    -o|--out-dir) OUT_DIR="$2"; shift 2 ;;
    -w|--work-dir) WORK_DIR="$2"; shift 2 ;;
    --force) FORCE=true; shift ;;
    --upload) UPLOAD=true; shift ;;
    --help)
      echo "Usage: $0 [-o OUTDIR] [-w WORKDIR] [--force] [--upload] [VERSION...]"
      echo "  VERSION     Released version to build (default: every stable release from 0.5.0)"
      echo "  -o OUTDIR   Directory for the tarballs and .sha256 files (default: bin/cloud-ui)"
      echo "  -w WORKDIR  Directory for the tag exports (default: OUTDIR/work), safe to delete afterwards"
      echo "  --force     Build a version again when its files are already in OUTDIR"
      echo "  --upload    Upload the files of each version to its GitHub release"
      exit 0 ;;
    -*) echo "Unknown option: $1"; exit 1 ;;
    *) VERSIONS+=("$1"); shift ;;
  esac
done

if [ ${#VERSIONS[@]} -eq 0 ]; then
  while read -r tag; do
    printf '%s\n' 0.5.0 "$tag" | sort -C -V && VERSIONS+=("$tag")
  done < <(git tag -l 'release/*' | sed -n -E 's|^release/([0-9]+\.[0-9]+\.[0-9]+)$|\1|p' | sort -V)
  [ ${#VERSIONS[@]} -gt 0 ] || { msg_err "No release tag from 0.5.0 on. Run git fetch --tags."; exit 1; }
fi

mkdir -p "$OUT_DIR"
OUT_DIR=$(realpath "$OUT_DIR")
WORK_DIR=${WORK_DIR:-${OUT_DIR}/work}

msg_info "Versions: ${VERSIONS[*]}"

verify() {
  (cd "$OUT_DIR" && [ -f "$1" ] && [ -f "$1.sha256" ] && shasum -a 256 -c "$1.sha256" >/dev/null 2>&1)
}

for VERSION in "${VERSIONS[@]}"; do
  NAME=jetkvm-cloud-ui-${VERSION}.tar.gz
  ARCHIVE=${OUT_DIR}/${NAME}

  if [ "$FORCE" = false ] && verify "${NAME}"; then
    msg_info "Skipping ${VERSION}: ${ARCHIVE} exists and matches its checksum"
  else
    # The tags do not contain build_cloud_ui.sh, so the current script runs in an export of each tag.
    msg_info "Exporting release/${VERSION} to ${WORK_DIR}/${VERSION}..."
    mkdir -p "${WORK_DIR}/${VERSION}"
    git archive "release/${VERSION}" | tar -x -C "${WORK_DIR}/${VERSION}"
    (cd "${WORK_DIR}/${VERSION}" && "${SCRIPT_PATH}/build_cloud_ui.sh" -v "${VERSION}" -o "${OUT_DIR}")
  fi

  if [ "$UPLOAD" = true ]; then
    verify "${NAME}" || { msg_err "${ARCHIVE} does not match ${ARCHIVE}.sha256, not uploading"; exit 1; }
    msg_info "Uploading to the GitHub release release/${VERSION}..."
    gh release upload "release/${VERSION}" "${ARCHIVE}" "${ARCHIVE}.sha256" --clobber
  fi
done

msg_ok "Done: ${VERSIONS[*]}"
