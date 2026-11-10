#!/bin/bash
set -e

export DISPLAY=:99

echo "[ENTRYPOINT] Starting Xvfb virtual framebuffer on $DISPLAY (1920x1080x24)..."
Xvfb :99 -screen 0 1920x1080x24 -nolisten tcp -ac &
XVFB_PID=$!
sleep 1

echo "[ENTRYPOINT] Starting Fluxbox window manager..."
if command -v fluxbox >/dev/null 2>&1; then
    fluxbox &
fi

echo "[ENTRYPOINT] Starting x11vnc server on port 5900..."
if command -v x11vnc >/dev/null 2>&1; then
    x11vnc -display :99 -forever -nopw -shared -bg -quiet
fi

echo "[ENTRYPOINT] Starting noVNC web viewer on port 6080 (http://localhost:6080/vnc.html)..."
if command -v websockify >/dev/null 2>&1; then
    NOVNC_DIR=""
    if [ -d "/usr/share/novnc" ]; then
        NOVNC_DIR="/usr/share/novnc"
    elif [ -d "/usr/share/novnc-core" ]; then
        NOVNC_DIR="/usr/share/novnc-core"
    fi

    if [ -n "$NOVNC_DIR" ]; then
        # Create redirect index.html so opening http://localhost:6080 directly works
        if [ ! -f "$NOVNC_DIR/index.html" ] && [ -f "$NOVNC_DIR/vnc.html" ]; then
            ln -s "$NOVNC_DIR/vnc.html" "$NOVNC_DIR/index.html" 2>/dev/null || true
        fi
        websockify --web="$NOVNC_DIR" 6080 localhost:5900 >/dev/null 2>&1 &
    fi
fi

echo "[ENTRYPOINT] Starting Python Parser Worker..."
exec python src/main.py
