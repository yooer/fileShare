#!/usr/bin/env bash
# 交叉编译所有平台并打包到 dist/。用法: scripts/release.sh v1.0.0
# 程序只用标准库、不依赖 cgo，所以在任何一台装了 Go 的机器上都能编译出全部平台的版本。
set -euo pipefail

VERSION="${1:-dev}"
cd "$(dirname "$0")/.."
rm -rf dist
mkdir -p dist

# 格式: GOOS/GOARCH[/GOARM]
TARGETS=(
  linux/amd64
  linux/arm64
  linux/arm/7
  windows/amd64
  darwin/amd64
  darwin/arm64
)

for t in "${TARGETS[@]}"; do
  IFS=/ read -r os arch arm <<<"$t"
  name="fileShare_${VERSION}_${os}_${arch}${arm:+v$arm}"
  stage="dist/$name/fileShare"
  bin="share"; [ "$os" = windows ] && bin="share.exe"
  mkdir -p "$stage"
  echo "编译 $name"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" GOARM="$arm" \
    go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o "$stage/$bin" .
  cp README.md "$stage/"
  [ -f LICENSE ] && cp LICENSE "$stage/"
  if [ "$os" = linux ]; then cp -r deploy "$stage/"; fi
  if [ "$os" = windows ]; then
    (cd "dist/$name" && python3 -m zipfile -c "../$name.zip" fileShare)
  else
    tar -C "dist/$name" -czf "dist/$name.tar.gz" fileShare
  fi
  rm -rf "dist/$name"
done

(cd dist && sha256sum *.tar.gz *.zip > SHA256SUMS)
ls -lh dist
