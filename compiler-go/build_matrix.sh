#!/usr/bin/env bash
# ============================================================================
# starcc-go · 30+ 操作系统架构 构建矩阵
# 用法: bash build_matrix.sh [输出目录]   （默认 out/）
# 用户用自己的 Go 工具链编译对应版本；本仓库仅作为源码提供方。
# ============================================================================
set -u
OUT="${1:-out}"
mkdir -p "$OUT"

# GOOS/GOARCH 矩阵（30+ 架构组合）
MATRIX=(
  "windows amd64"     "windows 386"      "windows arm64"   "windows arm"
  "linux   amd64"     "linux   386"      "linux   arm64"   "linux   arm"
  "linux   riscv64"   "linux   loong64"  "linux   ppc64"   "linux   ppc64le"
  "linux   s390x"     "linux   mips"     "linux   mipsle"  "linux   mips64"
  "linux   mips64le"
  "darwin  amd64"     "darwin  arm64"
  "freebsd amd64"     "freebsd arm64"    "freebsd 386"
  "netbsd  amd64"     "netbsd  arm64"    "netbsd  386"
  "openbsd amd64"     "openbsd arm64"    "openbsd 386"
  "dragonfly amd64"
  "solaris amd64"     "illumos amd64"
  "aix     ppc64"
  "plan9   amd64"     "plan9   386"
  "android amd64"     "android arm64"
  "ios     amd64"     "ios     arm64"
  "js      wasm"      "wasip1 wasm"
)

ok=0; fail=0
for entry in "${MATRIX[@]}"; do
  goos="${entry%% *}"
  goarch="${entry##* }"
  ext=""
  [ "$goos" = "windows" ] && ext=".exe"
  target="$OUT/starcc-go-${goos}-${goarch}${ext}"
  if GOOS="$goos" GOARCH="$goarch" CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" \
      -o "$target" "$(dirname "$0")" 2>"$OUT/err-${goos}-${goarch}.log"; then
    echo "OK   $target"
    ok=$((ok+1))
  else
    echo "FAIL $goos/$goarch（详见 $OUT/err-${goos}-${goarch}.log）"
    fail=$((fail+1))
  fi
done

echo "-----"
echo "成功 $ok / 失败 $fail （共 ${#MATRIX[@]} 组架构）"
