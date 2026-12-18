#!/usr/bin/env bash
# Called only after all final artifacts have been downloaded to one directory.
set -euo pipefail
(( $# >= 2 )) || { echo 'Missing release asset matrix' >&2; exit 1; }
dir=$1; shift
cd "$dir"
shopt -s dotglob nullglob
actual=(*)
(( ${#actual[@]} == $# )) || { echo 'Unexpected asset count' >&2; exit 1; }
declare -A expected=()
for name in "$@"; do
  [[ "$name" != */* && "$name" != SHA256SUMS.txt && -f "$name" && ! -L "$name" && -s "$name" && ! ${expected[$name]+x} ]] || { echo 'Missing, duplicate or invalid asset' >&2; exit 1; }
  expected[$name]=1
done
for name in "${actual[@]}"; do
  [[ ${expected[$name]+x} ]] || { echo "Unexpected asset: $name" >&2; exit 1; }
done
sha256sum -- "$@" > SHA256SUMS.txt
[[ $(wc -l < SHA256SUMS.txt) -eq $# ]]
sha256sum --strict --check SHA256SUMS.txt
