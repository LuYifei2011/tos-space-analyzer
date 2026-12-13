"""Exercise the built app in a temporary, synthetic development share."""
import os
import random
import re
import subprocess
import tempfile
import time
from pathlib import Path


def fixture(root):
    def sparse(name, size, modified=1609459200):
        target = root / name
        target.parent.mkdir(parents=True, exist_ok=True)
        with target.open("xb") as stream:
            stream.truncate(size)
        os.utime(target, (modified, modified))

    sparse("影视/纪录片/潮汐之间 · 4K.mkv", 8_300_000_000)
    sparse("影视/纪录片/山的另一侧.MKV", 6_200_000_000)
    sparse("影视/家庭电影/故园夏日.mkv", 5_000_000_000)
    sparse("影视/家庭电影/海边旅行.mkv", 5_800_000_000, int(time.time()))
    sparse("影视/家庭电影/生日合集.mp4", 3_390_000_000)
    sparse("影视/短片/夜航.mp4", 1_970_000_000)
    sparse("家庭相册/空白/empty.txt", 0)
    sparse("系统备份/镜像/Studio.img", 7_394_000_000)
    sparse("系统备份/镜像/Linux.iso", 3_392_200_000)
    sparse("系统备份/归档/2023 项目.zip", 5_400_000_000)
    sparse("系统备份/归档/2024 项目.7z", 4_400_000_000)
    sparse("系统备份/归档/合同与收据.zip", 1_940_000_000)
    rng = random.Random(167)
    for folder, ext, size, count in [
        ("家庭相册/大理", "jpg", 23, 190), ("家庭相册/上海", "heic", 31, 250),
        ("家庭相册/厦门", "dng", 49, 142), ("音乐/现场录音", "flac", 78, 52),
        ("音乐/编曲", "wav", 125, 33), ("工作/年度报告", "pdf", 8, 140),
        ("工作/设计稿", "psd", 230, 20), ("工作/演示", "pptx", 38, 40),
        ("工作/开源项目", "js", 1, 48),
    ]:
        for i in range(count):
            sparse(f"{folder}/素材_{i:04d}.{ext}", int((0.3 + rng.random()) * size * 1e6),
                   1609459200 + rng.randrange(25000000, 185000000))
    for folder in ["影视/待整理", "工作/草稿", "音乐/收藏"]:
        (root / folder).mkdir(exist_ok=True, parents=True)
    for name in ["工作/说明.txt", "系统备份/说明备份.txt"]:
        (root / name).write_text("same test content" * 10000)


if __name__ == "__main__":
    root = Path(__file__).resolve().parents[1]
    os.chdir(root)
    subprocess.run(["npm", "run", "build"], check=True)
    subprocess.run(["go", "build", "-o", "build/dev-server", "./server"], check=True)
    with tempfile.TemporaryDirectory(prefix="space-scan-") as tmp:
        share = Path(tmp) / "示例空间"
        fixture(share)
        with subprocess.Popen(["build/dev-server", "--dev", "--listen", "127.0.0.1:0",
                               "--files-root", str(share)], stderr=subprocess.PIPE, text=True) as server:
            try:
                first = server.stderr.readline()
                address = re.search(r"127[.]0[.]0[.]1:[0-9]+", first)
                if not address:
                    raise RuntimeError(first)
                subprocess.run(["node", "tests/browser.cjs", "http://" + address[0]], check=True)
            finally:
                server.terminate()
