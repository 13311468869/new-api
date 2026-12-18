#!/usr/bin/env bash
# 上线前定制功能基线比对。
#
# 目的：防止「源码里没有某个定制模块，编出来的二进制悄悄少了页面和接口」这类事故。
# 2026-12-18 官方 Key 管理就是这样丢的（user43 起用本仓库源码换二进制，源码里从来没有该模块）。
#
# 用法：
#   scripts/check-customization.sh <待上线的 new-api 二进制>
#   scripts/check-customization.sh <二进制> --source-only   # 只查源码清单，不扫二进制
#
# 退出码：0 全绿；1 有缺失（禁止上线）；2 参数错误。
set -uo pipefail

BIN="${1:-}"
MODE="${2:-}"
if [ -z "$BIN" ] && [ "$MODE" != "--source-only" ]; then
  echo "用法: $0 <new-api 二进制> [--source-only]" >&2
  exit 2
fi

DIR="$(cd "$(dirname "$0")" && pwd)"
REPO="$(cd "$DIR/.." && pwd)"
HARD="$DIR/feature-baseline.txt"
SOFT="$DIR/feature-baseline-soft.txt"

missing=0

echo "== 1/3 源码清单检查 =="
required_files=(
  "controller/bailian.go"
  "model/bailian_key.go"
  "model/bailian_task.go"
  "service/bailian_billing.go"
  "service/bailian_overview.go"
  "controller/channel_cost.go"
  "service/gross_margin.go"
  "service/log_export_task.go"
  "web/src/features/bailian/index.tsx"
  "web/src/routes/_authenticated/bailian/index.tsx"
)
for file in "${required_files[@]}"; do
  if [ -f "$REPO/$file" ]; then
    echo "  OK   $file"
  else
    echo "  MISS $file"
    missing=1
  fi
done

echo "== 2/3 路由注册检查 =="
for route in "Group(\"/bailian\")" "/channel_cost" "/pricing/discounts"; do
  if grep -rqsF -- "$route" "$REPO/router"; then
    echo "  OK   router 含 $route"
  else
    echo "  MISS router 不含 $route"
    missing=1
  fi
done
if grep -rqsF -- "user-discounts" "$REPO/web/src/hooks" || grep -rqsF -- "/bailian" "$REPO/web/src/hooks"; then
  echo "  OK   侧边栏含定制入口"
else
  echo "  MISS 侧边栏缺定制入口"
  missing=1
fi

if [ "$MODE" = "--source-only" ]; then
  [ "$missing" -eq 0 ] && echo "结果：源码侧通过" || echo "结果：源码侧有缺失，禁止上线"
  exit "$missing"
fi

echo "== 3/3 二进制字符串检查 =="
if [ ! -f "$BIN" ]; then
  echo "  MISS 二进制不存在: $BIN" >&2
  exit 2
fi

hits="$(mktemp)"
trap 'rm -f "$hits"' EXIT
# 一次扫描，取出命中的清单行
if ! LC_ALL=C grep -a -F -o -f "$HARD" "$BIN" | sort -u > "$hits"; then
  echo "  MISS 二进制不含任何基线字符串（是不是空文件？）" >&2
  missing=1
fi
while IFS= read -r line; do
  case "$line" in ''|'#'*) continue ;; esac
  if grep -qxF -- "$line" "$hits"; then
    echo "  OK   $line"
  else
    echo "  MISS $line"
    missing=1
  fi
done < "$HARD"

echo "== 软指标（页面文案，仅告警） =="
soft_hits="$(mktemp)"
trap 'rm -f "$hits" "$soft_hits"' EXIT
if LC_ALL=C grep -a -F -o -f "$SOFT" "$BIN" | sort -u > "$soft_hits"; then
  while IFS= read -r line; do
    case "$line" in ''|'#'*) continue ;; esac
    if grep -qxF -- "$line" "$soft_hits"; then
      echo "  OK   $line"
    else
      echo "  WARN $line（前端文案没进产物，请确认前端是否重新构建）"
    fi
  done < "$SOFT"
fi

if [ "$missing" -eq 0 ]; then
  echo "结果：基线比对通过（$(wc -l < "$HARD" | tr -d ' ') 条硬指标全部命中）"
  exit 0
fi
echo "结果：基线比对失败，禁止上线" >&2
exit 1
