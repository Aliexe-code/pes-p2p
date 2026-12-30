#!/bin/sh
# Build 32-bit dinput8 proxy (PES 2013 is 32-bit). Needs mingw i686:
#   apt install g++-mingw-w64-i686
set -eu
cd "$(dirname "$0")"
mkdir -p dist
i686-w64-mingw32-g++ -O2 -std=c++17 -fno-rtti -fno-exceptions -shared \
  -static-libgcc -static-libstdc++ \
  -o dist/dinput8.dll dinput8_proxy.cpp dinput8.def \
  -ldxguid -lws2_32 -lole32
echo "built dll/dist/dinput8.dll"
i686-w64-mingw32-objdump -p dist/dinput8.dll | grep -A6 "Export Table" || true
sha256sum dist/dinput8.dll
