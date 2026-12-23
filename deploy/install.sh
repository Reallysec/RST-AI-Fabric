#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.
# Offline installer: run inside the extracted package directory.
#   ./install.sh                     fresh install in this directory
#   sudo ./install.sh updater [DIR]  install/refresh only the one-click upgrade helper for the
#                                    gateway installed in DIR (default: this directory)
set -euo pipefail
cd "$(dirname "$0")"
PKG_DIR=$(pwd)
UPDATER_SKIPPED=

# updater_hint DIR: how to install the upgrade helper later (paths shell-quoted).
updater_hint() {
  printf 'sudo %q updater %q' "$PKG_DIR/install.sh" "$1"
}

# install_updater DIR: install the upgrade helper (systemd service, root) for the gateway in DIR.
install_updater() {
  local dir=$1 esc
  if [ "$(id -u)" -ne 0 ]; then
    UPDATER_SKIPPED=$dir
    echo "警告：未以 root 运行，没有安装升级助手，控制台一键升级不可用（updater/ 目录的属主也要由它设置）。"
    echo "      安装完成后请执行：$(updater_hint "$dir")"
    return 0
  fi
  command -v systemctl >/dev/null || { echo "未找到 systemd，跳过升级助手（仍可按手册离线升级）"; return 0; }
  [ -f "$dir/.env" ] || { echo "$dir 下没有 .env，不是 RST AI Fabric 安装目录"; return 1; }
  case $dir in
    *$'\n'*) echo "安装目录名包含换行符，无法安装升级助手"; return 1 ;;
  esac
  install -D -m 755 "$PKG_DIR/upgrade-helper/rst-ai-fabric-updater" /usr/local/libexec/rst-ai-fabric/rst-ai-fabric-updater
  # The unit quotes the directory ("@INSTALL_DIR@"): escape what is special inside a quoted
  # systemd argument (\ " % $), then what is special in a sed replacement (\ & and the # delimiter).
  esc=$(printf '%s\n' "$dir" | sed -e 's/[\\"]/\\&/g' -e 's/%/%%/g' -e 's/\$/$$/g' -e 's/[\\&#]/\\&/g')
  sed "s#@INSTALL_DIR@#$esc#g" "$PKG_DIR/upgrade-helper/rst-ai-fabric-updater.service" > /etc/systemd/system/rst-ai-fabric-updater.service
  systemctl daemon-reload
  systemctl enable rst-ai-fabric-updater >/dev/null 2>&1
  systemctl restart rst-ai-fabric-updater
  echo "升级助手已安装并启动（systemctl status rst-ai-fabric-updater）"
}

if [ "${1:-}" = "updater" ]; then
  target=$(cd "${2:-.}" && pwd)
  [ "$(id -u)" -eq 0 ] || { echo "请以 root 执行：$(updater_hint "$target")"; exit 1; }
  install_updater "$target"
  exit 0
fi

command -v docker >/dev/null || { echo "需要先安装 Docker 与 docker compose 插件"; exit 1; }
docker compose version >/dev/null 2>&1 || { echo "需要 docker compose 插件（docker compose version 无输出）"; exit 1; }
[ -s /etc/machine-id ] || { echo "/etc/machine-id 不存在或为空，License 无法绑定本机（可执行 systemd-machine-id-setup 生成）"; exit 1; }

# A fixed compose project name keeps the database volume independent of the
# directory (and so of the version) the package was extracted to. 1.0
# installs named it after the extract directory (rst-ai-fabric-<ver>-linux-<arch>_pgdata),
# so look for any Fabric database volume, not just the 1.1+ name.
PROJECT=rst-ai-fabric
if [ ! -f .env ]; then
  existing=$(docker volume ls -q | grep -E '^rst-ai-fabric[a-z0-9-]*_pgdata$' || true)
  if [ -n "$existing" ]; then
    echo "检测到本机已有 RST AI Fabric 数据（卷 $(echo "$existing" | tr '\n' ' ')）。"
    echo "升级请勿在新目录重新安装：按《部署运维手册》第 9 节，导入新镜像后在原安装目录修改版本号并重启。"
    exit 1
  fi
fi

echo "导入镜像..."
gunzip -c images.tar.gz | docker load

if [ ! -f .env ]; then
  # Holds the database password and metrics token: owner-only.
  (umask 077 && cp .env.example .env)
  pw=$(head -c 18 /dev/urandom | base64 | tr -d '/+=')
  sed -i "s/^POSTGRES_PASSWORD=.*/POSTGRES_PASSWORD=$pw/" .env
  mt=$(head -c 24 /dev/urandom | base64 | tr -d "/+=")
  sed -i "s/^RST_FABRIC_METRICS_TOKEN=.*/RST_FABRIC_METRICS_TOKEN=$mt/" .env
  printf '\n# Compose project name: keeps container and volume names stable across versions.\nCOMPOSE_PROJECT_NAME=%s\n' "$PROJECT" >> .env
  echo "已生成 .env（数据库密码与 /metrics 监控令牌随机）"
fi

# docker load can fail (full disk, broken archive) and still exit 0, so check that every image compose
# starts is here; otherwise compose would try to pull it, which fails offline with a less clear message.
missing=""
for img in $(docker compose config --images 2>/dev/null); do
  docker image inspect "$img" >/dev/null 2>&1 || missing="$missing $img"
done
if [ -n "$missing" ]; then
  echo "镜像导入失败，本机没有:$missing"
  echo "请检查磁盘空间（df -h）和安装包是否完整，然后重新运行 ./install.sh"
  exit 1
fi

# The helper prepares ./updater (shared with the gateway container) before the first start.
install_updater "$PKG_DIR"

docker compose up -d
echo "启动完成。初始管理员密码见: docker compose logs rst-ai-fabric | grep password"
echo "访问 http://<本机IP>:$(grep ^RST_FABRIC_PORT .env | cut -d= -f2)"
if [ -n "$UPDATER_SKIPPED" ]; then
  echo
  echo "警告：升级助手未安装（本次未以 root 运行），控制台一键升级不可用。请执行："
  echo "  $(updater_hint "$UPDATER_SKIPPED")"
fi
