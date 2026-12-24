# -*- coding: utf-8 -*-
"""生成 BrowserMux 的全部图标：三路输入汇入一个多路复用器（mux 的电路符号），输出一路。

用法：uv run --with pillow python tools/gen_mux_logo.py
"""
from pathlib import Path

from PIL import Image, ImageDraw

ROOT = Path(__file__).resolve().parent.parent
BASE = 1024
BLUE, WHITE = (37, 68, 200, 255), (255, 255, 255, 255)
INPUTS = [(300, (255, 176, 32, 255)), (512, (52, 211, 153, 255)), (724, (244, 114, 182, 255))]


def render(size: int) -> Image.Image:
    scale = 4 if size <= 256 else 2
    canvas = Image.new("RGBA", (size * scale, size * scale), (0, 0, 0, 0))
    draw = ImageDraw.Draw(canvas)
    k = size * scale / BASE

    def p(*xy):
        return [v * k for v in xy]

    # 小尺寸下加粗线条，否则 16px 托盘图标会糊成一团
    line = 92 if size <= 32 else 64
    dot = 84 if size <= 32 else 66
    draw.rounded_rectangle(p(32, 32, 992, 992), radius=216 * k, fill=BLUE)
    for y, color in INPUTS:
        draw.line(p(190, y, 480, y), fill=color, width=round(line * k))
        draw.ellipse(p(190 - dot, y - dot, 190 + dot, y + dot), fill=color)
    draw.line(p(640, 512, 880, 512), fill=WHITE, width=round(line * k))
    draw.polygon(p(430, 176, 690, 336, 690, 688, 430, 848), fill=WHITE)
    return canvas.resize((size, size), Image.LANCZOS)


def save_ico(path: Path, sizes: list[int]) -> None:
    frames = [render(s) for s in sizes]
    frames[-1].save(path, format="ICO", sizes=[(s, s) for s in sizes], append_images=frames[:-1])


def main() -> None:
    for rel, size in {
        "build/appicon.png": 1024,
        "frontend/public/favicon.png": 256,
        "frontend/src/resources/images/logo.png": 128,
        "backend/instance_window_marker_logo.png": 128,
    }.items():
        render(size).save(ROOT / rel, optimize=True)
    save_ico(ROOT / "build/windows/icon.ico", [16, 20, 24, 32, 40, 48, 64, 128, 256])
    save_ico(ROOT / "backend/internal/tray/icon.ico", [16, 20, 24, 32, 40, 48, 64])


if __name__ == "__main__":
    main()
