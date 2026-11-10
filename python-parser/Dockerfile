# syntax=docker/dockerfile:1

FROM mcr.microsoft.com/playwright/python:v1.50.0-jammy

ENV PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1 \
    DEBIAN_FRONTEND=noninteractive \
    DISPLAY=:99

WORKDIR /app

# Install Xvfb (virtual display), fluxbox (window manager), x11vnc & noVNC (web live view)
RUN apt-get update && apt-get install -y --no-install-recommends \
    xvfb \
    fluxbox \
    x11vnc \
    novnc \
    websockify \
    net-tools \
    && rm -rf /var/lib/apt/lists/*

COPY requirements.txt .
RUN pip install --no-cache-dir -r requirements.txt
RUN playwright install chromium

COPY entrypoint.sh .
RUN chmod +x entrypoint.sh

COPY src/ ./src/

EXPOSE 6080

ENTRYPOINT ["./entrypoint.sh"]
