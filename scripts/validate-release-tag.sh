#!/bin/sh
# Usage: validate-release-tag.sh desktop|mobile TAG
set -eu
export LC_ALL=C
[ "$#" -eq 2 ] || { echo 'Expected mode and tag' >&2; exit 1; }
mode=$1
tag=$2
[ "${#tag}" -le 80 ] && [ -n "$tag" ] || exit 1
case "$tag" in *[!a-zA-Z0-9.-]*) exit 1 ;; esac
case "$mode" in
  desktop) version=$tag ;;
  mobile) case "$tag" in android-*|ios-*|mobile-*) version=${tag#*-} ;; *) exit 1 ;; esac ;;
  *) exit 1 ;;
esac
printf '%s\n' "$version" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+(-((alpha|beta|rc)\.[0-9]+|fork))?$'
