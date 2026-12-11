"""Fill demo-media/ with generated sample memes, so the app runs without a bot.

    python scripts/make_demo_media.py

Needs Pillow; ffmpeg as well for the video clips. Fonts are looked up in the
usual Windows and Linux places.
"""

import colorsys
import os
import random
import shutil
import subprocess
import sys
import time
from pathlib import Path

from PIL import Image, ImageDraw, ImageFont

OUT = Path(__file__).resolve().parent.parent / "demo-media"
rng = random.Random(42)


def font(size, *names):
    for name in names:
        for base in ("C:/Windows/Fonts", "/usr/share/fonts/opentype/noto", "/usr/share/fonts/truetype/noto"):
            try:
                return ImageFont.truetype(f"{base}/{name}", size)
            except OSError:
                pass
    sys.exit(f"no usable font among {names}")


def text_font(size):
    return font(size, "msjhbd.ttc", "NotoSansCJK-Bold.ttc")


def emoji_font(size):
    return font(size, "seguiemj.ttf", "NotoColorEmoji.ttf")


def rgb(h, s, v):
    return tuple(int(c * 255) for c in colorsys.hsv_to_rgb(h % 1, s, v))


def canvas(w, h, hue):
    """A diagonal two-color gradient."""
    tiny = Image.new("RGB", (2, 2))
    tiny.putdata([rgb(hue, 0.55, 0.95), rgb(hue + 0.05, 0.6, 0.85), rgb(hue + 0.06, 0.6, 0.8), rgb(hue + 0.13, 0.65, 0.6)])
    return tiny.resize((w, h), Image.BICUBIC)


def caption(d, w, y, text, size):
    f = text_font(size)
    while d.textlength(text, font=f) > w * 0.92:
        size -= 2
        f = text_font(size)
    d.text((w / 2, y), text, font=f, anchor="mm", fill="white", stroke_width=max(3, size // 12), stroke_fill="black")


def meme(w, h, hue, emoji, top, bottom):
    img = canvas(w, h, hue)
    d = ImageDraw.Draw(img)
    d.text((w / 2, h / 2), emoji, font=emoji_font(int(min(w, h) * 0.42)), anchor="mm", embedded_color=True)
    caption(d, w, h * 0.12, top, int(min(w, h) * 0.09))
    caption(d, w, h * 0.89, bottom, int(min(w, h) * 0.09))
    return img


ALBUMS = {
    "日常/上班族的一天": ("💼🥱☕📈🫠", ["星期一", "早上九點", "主管說有空嗎", "這個很簡單", "下班前五分鐘"], ["又來了", "我先請假", "我的靈魂已離職", "然後就加班了", "咖啡救我"]),
    "日常/貓貓": ("🐱😼🙀😹🐈", ["我家主子", "凌晨三點", "新買的沙發", "紙箱 vs 貓窩", "你在看什麼"], ["不給摸", "開始跑酷", "謝謝招待", "紙箱完勝", "罐罐呢"]),
    "日常/狗勾": ("🐶🐕🦮🐩🌭", ["聽到散步", "聽到洗澡", "我沒有咬拖鞋", "零食在哪"], ["尾巴起飛", "原地裝死", "是拖鞋先動手的", "我都知道"]),
    "工程師/Debug 日記": ("🐛💻🔥🤡🧯", ["在我電腦上可以跑", "只改了一行", "星期五部署", "這段是誰寫的", "測試都過了"], ["那把你的電腦交出來", "全站掛了", "週末再見", "git blame: 我", "因為沒有測試"]),
    "工程師/需求變更": ("📋🫨📞🗿📌", ["PM：很簡單", "客戶：跟上次一樣", "規格書", "改個顏色"], ["三個月後", "上次是哪次", "最終版 v17", "要重寫"]),
    "美食/宵夜罪惡": ("🍜🍕🍔🧋🍟", ["說好的減肥", "只喝一口", "明天再開始", "這是沙拉"], ["從下週起", "整杯沒了", "明天又明天", "有菜就是沙拉"]),
    "遊戲/抽卡": ("🎰🎮💸✨🎲", ["這發一定中", "課長登場", "保底 90 抽", "單抽出奇蹟"], ["並沒有", "錢包哭了", "歪了", "奇蹟沒出現"]),
    "遊戲/隊友": ("🫵🎯🏃🧟🛡️", ["隊友：我carry", "開局三分鐘", "補師在哪", "相信我"], ["0/12/1", "對面 15 分", "在拍風景", "不要相信他"]),
    "Crawler/繪師A": ("🌸🌊🌙🍁🦋", ["春", "夏", "月夜", "秋"], ["插畫 01", "插畫 02", "插畫 03", "插畫 04"]),
    "Crawler/繪師B": ("🐉🦊🗡️🏯🎏", ["龍", "狐", "劍", "城"], ["設定稿", "草稿", "完稿", "背景"]),
}
SIZES = [(900, 900), (1080, 1350), (1200, 800), (900, 1600), (1600, 900), (800, 1000)]


def stamp(path, days_ago):
    at = time.time() - days_ago * 86400
    os.utime(path, (at, at))


def ffmpeg(*args):
    subprocess.run(["ffmpeg", "-v", "error", "-y", *args], check=True)


def main():
    shutil.rmtree(OUT, ignore_errors=True)
    for a, (album, (emojis, tops, bottoms)) in enumerate(ALBUMS.items()):
        folder = OUT / album
        folder.mkdir(parents=True)
        emojis = [c for c in emojis if c != "\ufe0f"]
        for i in range(rng.randint(9, 26)):
            w, h = rng.choice(SIZES)
            img = meme(w, h, a / len(ALBUMS) + rng.uniform(-0.06, 0.06), rng.choice(emojis), rng.choice(tops), rng.choice(bottoms))
            file = folder / f"{i + 1}.{'png' if i % 7 == 3 else 'webp' if i % 7 == 5 else 'jpg'}"
            img.save(file, quality=88)
            stamp(file, a * 2 + rng.uniform(0, 2))

    # A comic: one very long strip, and pages to read in order.
    comic = OUT / "日常/四格長圖"
    comic.mkdir()
    for i in range(3):
        panels = [meme(800, 800, 0.1 * i + 0.07 * p, "😀😐😨🤯💀👻"[p], f"第 {p + 1} 格", ["起", "承", "轉", "合", "續", "完"][p]) for p in range(6)]
        strip = Image.new("RGB", (800, 4800))
        for p, panel in enumerate(panels):
            strip.paste(panel, (0, 800 * p))
        strip.save(comic / f"長條漫畫 {i + 1}.jpg", quality=86)

    for album, emojis in {"日常/貓貓": "🐱🙀😹", "工程師/Debug 日記": "🔥🧯🐛"}.items():
        for i, e in enumerate(emojis):
            frames = []
            for t in range(16):
                img = canvas(480, 480, 0.3 * i + t / 16)
                size = 150 + 60 * abs(8 - t) // 8
                ImageDraw.Draw(img).text((240, 240 + 40 * abs(8 - t) // 8), e, font=emoji_font(size), anchor="mm", embedded_color=True)
                frames.append(img)
            frames[0].save(OUT / album / f"動圖 {i + 1}.gif", save_all=True, append_images=frames[1:], duration=70, loop=0)

    if not shutil.which("ffmpeg"):
        print("ffmpeg not found: no videos")
    else:
        (OUT / "影片/短片合集").mkdir(parents=True)
        for i, (size, src) in enumerate([
            ("540x960", "mandelbrot=s=540x960:r=30"), ("960x540", "testsrc2=s=960x540:r=30"),
            ("720x720", "life=s=180x180:mold=10:r=30:ratio=0.2:death_color=#402030:life_color=#ffd43b,scale=720:720:flags=neighbor"),
            ("540x960", "gradients=s=540x960:r=30:speed=0.05:nb_colors=4"),
        ]):
            ffmpeg("-f", "lavfi", "-i", src, "-f", "lavfi", "-i", f"sine=f={220 * (i + 2)}:r=44100", "-t", "8",
                   "-c:v", "libx264", "-preset", "veryfast", "-crf", "26", "-pix_fmt", "yuv420p", "-c:a", "aac", "-af", "volume=0.15",
                   # Half with the index at the end, the awkward case for seeking.
                   *(["-movflags", "+faststart"] if i % 2 else []), str(OUT / f"影片/短片合集/clip {i + 1} ({size}).mp4"))

    files = [f for f in OUT.rglob("*") if f.is_file()]
    print(f"{len(files)} files, {sum(f.stat().st_size for f in files) / 1e6:.1f} MB in {OUT}")


main()
