#!/bin/sh
# Adds a content hash to every asset address in the HTML (styles.css?v=1a2b3c),
# so browsers and CDNs fetch a changed file straight away after a deploy.
set -eu
root=$1
cd "$root"
find . -type f ! -name '*.html' ! -name '*.txt' | sed 's|^\./||' | while read -r file; do
  hash=$(sha256sum "$file" | cut -c1-12)
  pattern=$(printf '%s' "$file" | sed 's/[.]/\\./g')
  sed -i -E "s#\"((https://drivestead\.app)?/?)${pattern}\"#\"\1${file}?v=${hash}\"#g" ./*.html
done
