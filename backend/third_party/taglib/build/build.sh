#!/usr/bin/env bash
set -euo pipefail

wasi_loc="${1:?请指定 wasi-sdk 目录}"

cmake -DWASI_SDK_PREFIX="$wasi_loc" -DCMAKE_TOOLCHAIN_FILE="$wasi_loc/share/cmake/wasi-sdk.cmake" -B build .
cmake --build build --target taglib --parallel 4
mv build/taglib.wasm .

wasm-opt --strip -c -O3 taglib.wasm -o taglib.wasm
