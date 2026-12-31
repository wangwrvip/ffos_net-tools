#!/usr/bin/env bash
# 准备 arm64 交叉运行/冒烟所需的 sysroot（仅用于本机 qemu-aarch64 验证，不入包、不入库）。
#
# 做法：在项目内临时 apt 目录（.tmp/sysroot-arm64/apt）用非 root 的 apt-get 从 ubuntu-ports
# 下载 arm64 的 libc6/libgcc-s1/gcc-14-base deb，dpkg-deb 解包到 .tmp/sysroot-arm64/rootfs/，
# 并把动态加载器与 libc 复制到 rootfs/lib/（qemu-aarch64-static -L <sysroot> 按
# /lib/ld-linux-aarch64.so.1 查找）。完成后可用：
#   qemu-aarch64-static -L .tmp/sysroot-arm64/rootfs build/linux-arm64/bin/ss -h
#
# 用法：scripts/prepare-sysroot-arm64.sh
# 环境变量：SYSROOT_MIRROR 可覆盖 apt 源（默认 https USTC ubuntu-ports）；
#          SYSROOT_KEYRING 指定 Ubuntu archive keyring（默认 /usr/share/keyrings/ubuntu-archive-keyring.gpg）。
# 安全：与 fetch-tools.sh 一致，默认 HTTPS 镜像并启用 apt 仓库签名校验（不信任未认证包）。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
ROOT="${ROOT_DIR}/.tmp/sysroot-arm64"
MIRROR="${SYSROOT_MIRROR:-https://mirrors.ustc.edu.cn/ubuntu-ports}"
ARCH="arm64"

# Ubuntu 官方 archive keyring：apt 用它对仓库 InRelease/Packages 做签名校验（不启用 AllowUnauthenticated）。
KEYRING="${SYSROOT_KEYRING:-/usr/share/keyrings/ubuntu-archive-keyring.gpg}"
if [ ! -f "${KEYRING}" ]; then
  echo "错误：未找到 Ubuntu archive keyring：${KEYRING}（可用 SYSROOT_KEYRING 指定；缺少它无法校验仓库签名）" >&2
  exit 1
fi

# 已有完整 sysroot 时跳过。
if [ -f "${ROOT}/rootfs/lib/ld-linux-aarch64.so.1" ] && [ -f "${ROOT}/rootfs/lib/libc.so.6" ] && \
   [ -f "${ROOT}/.ok" ]; then
  echo "sysroot 已存在：${ROOT}/rootfs"
  exit 0
fi

rm -rf "${ROOT}"
mkdir -p "${ROOT}/apt/etc/apt/trusted.gpg.d" "${ROOT}/apt/var/lib/apt/lists/partial" \
  "${ROOT}/apt/var/cache/apt/archives/partial" "${ROOT}/apt/var/lib/dpkg" \
  "${ROOT}/rootfs" "${ROOT}/rootfs/lib"
touch "${ROOT}/apt/var/lib/dpkg/status"
# 把 Ubuntu archive keyring 复制进临时 apt 目录的 trusted.gpg.d/，让 apt 校验仓库签名。
cp "${KEYRING}" "${ROOT}/apt/etc/apt/trusted.gpg.d/ubuntu-archive-keyring.gpg"
: > "${ROOT}/apt/etc/apt/trusted.gpg"

# 使用项目内临时 apt 目录：不触碰系统 apt 数据库，不要求 root。
cat > "${ROOT}/apt/etc/apt/sources.list" <<EOS
deb [arch=${ARCH}] ${MIRROR} noble main universe
EOS

# 启用签名校验：显式指定临时目录内的 trusted.gpg.d/ 与空主 trusted.gpg（不读系统 keyring），
# 不设置 AllowInsecureRepositories / AllowUnauthenticated（apt 默认即拒绝未签名/未认证仓库）。
APT_COMMON=(
  -o "Dir=${ROOT}/apt"
  -o "Dir::Etc::sourcelist=${ROOT}/apt/etc/apt/sources.list"
  -o "Dir::Etc::sourceparts=-"
  -o "Dir::Etc::trusted=${ROOT}/apt/etc/apt/trusted.gpg"
  -o "Dir::Etc::trustedparts=${ROOT}/apt/etc/apt/trusted.gpg.d"
  -o "Dir::State::status=${ROOT}/apt/var/lib/dpkg/status"
  -o "APT::Architecture=${ARCH}"
  -o "APT::Architectures=${ARCH}"
  -o "Acquire::Languages=none"
)

echo "更新 ${ARCH} 软件包索引：${MIRROR}"
# 索引更新失败（网络/签名校验失败）必须终止，不得继续用旧索引或未校验数据下载。
apt-get "${APT_COMMON[@]}" update >/dev/null

echo "下载 ${ARCH} 基础库 deb（libc6/libgcc-s1/gcc-14-base）..."
apt-get "${APT_COMMON[@]}" install --download-only -y --no-install-recommends libc6 libgcc-s1 >/dev/null

shopt -s nullglob
debs=("${ROOT}/apt/var/cache/apt/archives/"*.deb)
if [ "${#debs[@]}" -eq 0 ]; then
  echo "错误：未下载到任何 deb 包（检查网络与 SYSROOT_MIRROR）" >&2
  exit 1
fi
for deb in "${debs[@]}"; do
  dpkg-deb -x "${deb}" "${ROOT}/rootfs"
done

# 复制动态加载器与 libc 到 rootfs/lib/，使 qemu-aarch64-static -L 能找到 /lib/ld-linux-aarch64.so.1。
ldsrc="${ROOT}/rootfs/usr/lib/aarch64-linux-gnu/ld-linux-aarch64.so.1"
libcsrc="${ROOT}/rootfs/usr/lib/aarch64-linux-gnu/libc.so.6"
if [ ! -f "${ldsrc}" ] || [ ! -f "${libcsrc}" ]; then
  echo "错误：解包目录缺少 arm64 动态加载器或 libc" >&2
  exit 1
fi
cp -a "${ldsrc}" "${ROOT}/rootfs/lib/ld-linux-aarch64.so.1"
cp -a "${libcsrc}" "${ROOT}/rootfs/lib/libc.so.6"
# 顺带复制 libm/libpthread 等基础库（存在时），供随包二进制按需加载。
for extra in libm.so.6 libpthread.so.0 libdl.so.2 librt.so.1 libresolv.so.2; do
  if [ -f "${ROOT}/rootfs/usr/lib/aarch64-linux-gnu/${extra}" ]; then
    cp -a "${ROOT}/rootfs/usr/lib/aarch64-linux-gnu/${extra}" "${ROOT}/rootfs/lib/${extra}"
  fi
done

# 清理临时下载目录，保留 rootfs。
rm -rf "${ROOT}/apt"
date -u +%Y-%m-%dT%H:%M:%SZ > "${ROOT}/.ok"
echo "arm64 sysroot 已生成：${ROOT}/rootfs"
echo "冒烟示例（随包 ss 需带上包内 lib/）："
echo "  qemu-aarch64-static -L ${ROOT}/rootfs -E LD_LIBRARY_PATH=${ROOT_DIR}/build/linux-arm64/lib build/linux-arm64/bin/ss -h"
