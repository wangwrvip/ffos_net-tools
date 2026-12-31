#!/usr/bin/env bash
# 下载并解包 Ubuntu noble 的 ss（iproute2）与 ethtool 运行时到
# third_party/tools/v<版本>/linux-<架构>/。
#
# 产物目录结构（相对应用根）：
#   third_party/tools/v<版本>/linux-<架构>/bin/{ss,ethtool}
#   third_party/tools/v<版本>/linux-<架构>/lib/*.so*   （二进制 NEEDED 闭包中除系统基础库外的依赖库）
#   third_party/tools/v<版本>/linux-<架构>/LICENSE.<包名>
#   third_party/tools/v<版本>/linux-<架构>/.ok          （完成标记）
#
# 做法：在项目内临时 apt 目录（.tmp/tools-fetch/<arch>/）用非 root 的 apt-get 下载
# iproute2 与 ethtool 及其依赖 deb，dpkg-deb 解包后用 readelf 计算 2 个可执行文件的
# NEEDED 闭包，只复制闭包内且非系统基础库（libc/libm/libstdc++/libgcc_s/libresolv 等）
# 的共享库；系统基础库由目标系统提供，不随包分发。
#
# 用法：scripts/fetch-tools.sh <amd64|arm64>
# 环境变量：TOOLS_MIRROR 可覆盖 apt 源（默认 amd64 用 USTC ubuntu，arm64 用 USTC ubuntu-ports）。
# 已完整获取且校验通过时直接跳过；校验失败会重新构建。
set -euo pipefail

if [ "$#" -ne 1 ]; then
  echo "用法：$0 <amd64|arm64>" >&2
  exit 1
fi

ARCH="$1"
case "${ARCH}" in
  amd64|arm64) ;;
  *)
    echo "错误：不支持的架构：${ARCH}（仅支持 amd64/arm64）" >&2
    exit 1
    ;;
esac

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
TOOLS_VERSION="1"
DEST_DIR="${ROOT_DIR}/third_party/tools/v${TOOLS_VERSION}/linux-${ARCH}"
WORK_DIR="${ROOT_DIR}/.tmp/tools-fetch/${ARCH}"
# apt 源：arm64 只能从 ubuntu-ports 取包；amd64 用普通 ubuntu 源；默认 HTTPS（避免明文链路被篡改）。
default_mirror="https://mirrors.ustc.edu.cn/ubuntu"
if [ "${ARCH}" = "arm64" ]; then
  default_mirror="https://mirrors.ustc.edu.cn/ubuntu-ports"
fi
MIRROR="${TOOLS_MIRROR:-${default_mirror}}"

# Ubuntu 官方 archive keyring：apt 用它对仓库 InRelease/Packages 做签名校验（不启用 AllowUnauthenticated）。
KEYRING="${TOOLS_KEYRING:-/usr/share/keyrings/ubuntu-archive-keyring.gpg}"
if [ ! -f "${KEYRING}" ]; then
  echo "错误：未找到 Ubuntu archive keyring：${KEYRING}（可用 TOOLS_KEYRING 指定；缺少它无法校验仓库签名）" >&2
  exit 1
fi

# 系统基础库由目标系统提供（glibc/libm/编译器运行时），不随包分发。
is_system_baseline() {
  case "$1" in
    libc.so.*|libm.so.*|libstdc++.so.*|libgcc_s.so.*|libresolv.so.*|libpthread.so.*|libdl.so.*|librt.so.*|ld-linux*.so.*)
      return 0 ;;
    *)
      return 1 ;;
  esac
}

# 已构建且文件齐全时跳过；校验标记存在时直接返回。
if [ -x "${DEST_DIR}/bin/ss" ] && [ -x "${DEST_DIR}/bin/ethtool" ] && [ -f "${DEST_DIR}/.ok" ]; then
  echo "ss/ethtool ${TOOLS_VERSION} ${ARCH} 已存在：${DEST_DIR}"
  exit 0
fi

rm -rf "${WORK_DIR}"
mkdir -p "${WORK_DIR}/apt/etc/apt/trusted.gpg.d" "${WORK_DIR}/apt/var/lib/apt/lists/partial" \
  "${WORK_DIR}/apt/var/cache/apt/archives/partial" "${WORK_DIR}/apt/var/lib/dpkg" \
  "${WORK_DIR}/extract" "${DEST_DIR}/bin" "${DEST_DIR}/lib"
: > "${WORK_DIR}/apt/etc/apt/trusted.gpg"
touch "${WORK_DIR}/apt/var/lib/dpkg/status"
# 把 Ubuntu archive keyring 复制进临时 apt 目录的 trusted.gpg.d/，让 apt 校验仓库签名。
cp "${KEYRING}" "${WORK_DIR}/apt/etc/apt/trusted.gpg.d/ubuntu-archive-keyring.gpg"

# 使用项目内临时 apt 目录：不触碰系统 apt 数据库，不要求 root。
cat > "${WORK_DIR}/apt/etc/apt/sources.list" <<EOF
deb [arch=${ARCH}] ${MIRROR} noble main universe
EOF

# 启用签名校验：显式指定临时目录内的 trusted.gpg.d/ 与空主 trusted.gpg（不读系统 keyring），
# 不设置 AllowInsecureRepositories / AllowUnauthenticated（apt 默认即拒绝未签名/未认证仓库）。
APT_COMMON=(
  -o "Dir=${WORK_DIR}/apt"
  -o "Dir::Etc::sourcelist=${WORK_DIR}/apt/etc/apt/sources.list"
  -o "Dir::Etc::sourceparts=-"
  -o "Dir::Etc::trusted=${WORK_DIR}/apt/etc/apt/trusted.gpg"
  -o "Dir::Etc::trustedparts=${WORK_DIR}/apt/etc/apt/trusted.gpg.d"
  -o "Dir::State::status=${WORK_DIR}/apt/var/lib/dpkg/status"
  -o "APT::Architecture=${ARCH}"
  -o "APT::Architectures=${ARCH}"
  -o "Acquire::Languages=none"
)

echo "更新 ${ARCH} 软件包索引：${MIRROR}"
# 索引更新失败（网络/签名校验失败）必须终止，不得继续用旧索引或未校验数据下载。
apt-get "${APT_COMMON[@]}" update >/dev/null

echo "下载 ${ARCH} iproute2 与 ethtool 及依赖 deb..."
apt-get "${APT_COMMON[@]}" install --download-only -y --no-install-recommends iproute2 ethtool >/dev/null

shopt -s nullglob
debs=("${WORK_DIR}/apt/var/cache/apt/archives/"*.deb)
if [ "${#debs[@]}" -eq 0 ]; then
  echo "错误：未下载到任何 deb 包（检查网络与 TOOLS_MIRROR）" >&2
  exit 1
fi
for deb in "${debs[@]}"; do
  # 额外校验 deb 自身完整性（签名校验在 apt 层完成；这里用 dpkg-deb 解包失败即终止兜底）。
  dpkg-deb -x "${deb}" "${WORK_DIR}/extract"
done

# 复制可执行文件：ss（iproute2）与 ethtool。
for pair in "ss:/bin/ss" "ethtool:/usr/sbin/ethtool"; do
  name="${pair%%:*}"
  rel="${pair#*:}"
  src="${WORK_DIR}/extract${rel}"
  if [ ! -x "${src}" ]; then
    # 不同发行版/镜像路径可能有差异，回退在 bin/sbin/usr 中查找。
    src="$(find "${WORK_DIR}/extract/bin" "${WORK_DIR}/extract/sbin" "${WORK_DIR}/extract/usr/bin" "${WORK_DIR}/extract/usr/sbin" -maxdepth 1 -type f -name "${name}" 2>/dev/null | head -1 || true)"
  fi
  if [ -z "${src}" ] || [ ! -x "${src}" ]; then
    echo "错误：解包目录缺少可执行文件 ${name}" >&2
    exit 1
  fi
  install -m 0755 "${src}" "${DEST_DIR}/bin/${name}"
done

# 在解包目录中查找共享库真实文件：优先普通文件，其次解析相对符号链接。
find_real_lib() {
  local soname="$1" candidate target
  candidate="$(find "${WORK_DIR}/extract/usr/lib" "${WORK_DIR}/extract/lib" -maxdepth 3 -type f -name "${soname}" 2>/dev/null | head -1 || true)"
  if [ -z "${candidate}" ]; then
    candidate="$(find "${WORK_DIR}/extract/usr/lib" "${WORK_DIR}/extract/lib" -maxdepth 3 -type l -name "${soname}" 2>/dev/null | head -1 || true)"
    if [ -n "${candidate}" ]; then
      target="$(readlink "${candidate}")"
      case "${target}" in
        /*) candidate="" ;;
        *) candidate="$(dirname "${candidate}")/${target}" ;;
      esac
      if [ -L "${candidate}" ]; then
        target="$(readlink "${candidate}")"
        case "${target}" in
          /*) candidate="" ;;
          *) candidate="$(dirname "${candidate}")/${target}" ;;
        esac
      fi
    fi
  fi
  if [ -n "${candidate}" ] && [ -f "${candidate}" ]; then
    printf '%s\n' "${candidate}"
  fi
}

# 计算 NEEDED 闭包：从 2 个可执行文件出发，递归复制依赖库到 DEST/lib。
declare -A seen=()
queue=()
for b in ss ethtool; do
  while IFS= read -r so; do
    [ -n "${so}" ] || continue
    queue+=("${so}")
  done < <(readelf -d "${DEST_DIR}/bin/${b}" | sed -n 's/.*NEEDED.*\[\(.*\)\].*/\1/p')
done
while [ "${#queue[@]}" -gt 0 ]; do
  so="${queue[0]}"
  queue=("${queue[@]:1}")
  if [ -n "${seen[${so}]+x}" ]; then continue; fi
  seen["${so}"]=1
  if is_system_baseline "${so}"; then continue; fi
  if [ -f "${DEST_DIR}/lib/${so}" ]; then
    src="${DEST_DIR}/lib/${so}"
  else
    src="$(find_real_lib "${so}")"
    if [ -z "${src}" ]; then
      echo "错误：解包目录中找不到依赖库 ${so}" >&2
      exit 1
    fi
    cp -L "${src}" "${DEST_DIR}/lib/${so}"
  fi
  while IFS= read -r next; do
    [ -n "${next}" ] || continue
    queue+=("${next}")
  done < <(readelf -d "${src}" | sed -n 's/.*NEEDED.*\[\(.*\)\].*/\1/p')
done

# 许可与版权说明。
for doc in iproute2 ethtool; do
  if [ -f "${WORK_DIR}/extract/usr/share/doc/${doc}/copyright" ]; then
    cp "${WORK_DIR}/extract/usr/share/doc/${doc}/copyright" "${DEST_DIR}/LICENSE.${doc}"
  fi
done

# 清理临时下载与解包目录，只保留最终产物。
rm -rf "${WORK_DIR}"
date -u +%Y-%m-%dT%H:%M:%SZ > "${DEST_DIR}/.ok"

echo "ss/ethtool ${TOOLS_VERSION} ${ARCH} 已生成：${DEST_DIR}"
du -sh "${DEST_DIR}/bin" "${DEST_DIR}/lib" 2>/dev/null || true
