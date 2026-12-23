#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.
# One-line install:
#   curl -fsSL https://raw.githubusercontent.com/Reallysec/RST-AI-Fabric/main/deploy/get.sh | sudo bash
# sudo drops the caller's environment, so settings go after it: ... | sudo RST_FABRIC_VERSION=1.3.0 bash
# Downloads the offline package of the latest release (or RST_FABRIC_VERSION) from the update site,
# checks its release signature, extracts it below RST_FABRIC_DIR and runs its install.sh.
#   RST_FABRIC_VERSION  version to install (default: the latest release)
#   RST_FABRIC_DIR      where the package is extracted (default /opt/rst-ai-fabric, ~/rst-ai-fabric without root)
#   RST_FABRIC_MIRROR   download site (default https://updates.reallysec.com/releases/rst-ai-fabric)
# Everything runs inside main, so a download cut short cannot run half a script.
set -euo pipefail

# Release signing public keys (internal/release/keys/*.pem). A signature is valid if any key verifies it.
RELEASE_KEYS=(
"-----BEGIN PUBLIC KEY-----
MCowBQYDK2VwAyEAvYZlItKUn++tSyY2vKvXuz8R/jUtNdaKkJOwQx8xyrA=
-----END PUBLIC KEY-----"
)

die() { echo "错误：$*" >&2; exit 1; }

# verify FILE SIGFILE PURPOSE: Ed25519 over "rst-ai-fabric-release-v1\0PURPOSE\0" + SHA-256(FILE)
# (internal/release/sign.go).
verify() {
  local file=$1 sigfile=$2 purpose=$3 key
  { printf 'rst-ai-fabric-release-v1\0%s\0' "$purpose"; openssl dgst -sha256 -binary "$file"; } > "$WORK/msg"
  base64 -d < "$sigfile" > "$WORK/sig" 2>/dev/null || return 1
  for key in "${RELEASE_KEYS[@]}"; do
    printf '%s\n' "$key" > "$WORK/key.pem"
    openssl pkeyutl -verify -pubin -inkey "$WORK/key.pem" -rawin -in "$WORK/msg" -sigfile "$WORK/sig" >/dev/null 2>&1 && return 0
  done
  return 1
}

main() {
  local mirror=${RST_FABRIC_MIRROR:-https://updates.reallysec.com/releases/rst-ai-fabric}
  local version=${RST_FABRIC_VERSION:-} arch dir name pkg c
  mirror=${mirror%/}

  [ "$(uname -s)" = Linux ] || die "只支持 Linux"
  case $(uname -m) in
    x86_64 | amd64) arch=amd64 ;;
    aarch64 | arm64) arch=arm64 ;;
    *) die "不支持的 CPU 架构 $(uname -m)，只有 x86_64 和 ARM64 的安装包" ;;
  esac
  for c in curl tar gzip openssl base64; do
    command -v "$c" >/dev/null || die "缺少 $c"
  done
  # install.sh checks these too; checking first avoids downloading 150 MB for nothing.
  command -v docker >/dev/null || die "需要先安装 Docker 20.10+ 与 docker compose 插件"
  docker compose version >/dev/null 2>&1 || die "需要 docker compose 插件（docker compose version 无输出）"

  WORK=$(mktemp -d)
  trap 'rm -rf "$WORK"' EXIT
  printf '%s\n' "${RELEASE_KEYS[0]}" > "$WORK/key.pem"
  openssl pkey -pubin -in "$WORK/key.pem" -noout >/dev/null 2>&1 \
    || die "本机的 OpenSSL 不支持 Ed25519（需要 1.1.1 或更高版本），无法校验安装包签名"

  if [ -z "$version" ]; then
    echo "查询最新版本..."
    curl -fsSL --retry 3 -o "$WORK/latest.json" "$mirror/latest.json" || die "无法访问 $mirror/latest.json"
    curl -fsSL --retry 3 -o "$WORK/latest.json.sig" "$mirror/latest.json.sig" || die "无法下载版本清单的签名"
    verify "$WORK/latest.json" "$WORK/latest.json.sig" manifest || die "版本清单的签名无效，已停止"
    version=$(sed -n 's/^ *"version": *"\([^"]*\)".*/\1/p' "$WORK/latest.json" | head -n 1)
  fi
  [[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$ ]] || die "版本号无效：$version"

  name=rst-ai-fabric-$version-linux-$arch
  if [ -n "${RST_FABRIC_DIR:-}" ]; then dir=$RST_FABRIC_DIR
  elif [ "$(id -u)" -eq 0 ]; then dir=/opt/rst-ai-fabric
  else dir=$HOME/rst-ai-fabric
  fi
  # Never suggest deleting it: its .env holds the database password of the data volume.
  [ -e "$dir/$name" ] && die "$dir/$name 已存在。安装没有完成时重新运行 $dir/$name/install.sh；升级请在控制台操作"

  echo "下载 RST AI Fabric $version（linux-$arch）..."
  pkg=$WORK/$name.tar.gz
  curl -fL --retry 3 -o "$pkg" "$mirror/$version/$name.tar.gz" || die "下载 $mirror/$version/$name.tar.gz 失败"
  curl -fsSL --retry 3 -o "$pkg.sig" "$mirror/$version/$name.tar.gz.sig" || die "无法下载安装包的签名"
  verify "$pkg" "$pkg.sig" file || die "安装包签名无效，已停止（文件可能被篡改或下载不完整）"
  echo "签名校验通过"

  # A validly signed package of another version or architecture must not be extracted here.
  # (List first: with pipefail, grep -q stopping early would fail the pipe and skip die.)
  c=$(tar -tzf "$pkg") || die "安装包无法读取"
  grep -qv "^$name/" <<<"$c" && die "安装包内容与 $name 不符，已停止"
  mkdir -p "$dir"
  tar -xzf "$pkg" -C "$dir"
  [ -x "$dir/$name/install.sh" ] || die "安装包里没有 $name/install.sh"
  echo "已解压到 $dir/$name"
  "$dir/$name/install.sh"
}

main "$@"
