#!/usr/bin/env python3
"""Post-process D2-generated docs/architecture.svg for crisp title hierarchy and icon spacing."""

import pathlib
import re
import sys


def polish(svg: str) -> str:
    # 1. Server title: bold 21px + extra spacing before subtitle lines.
    svg = re.sub(
        r'<tspan (x="[^"]+" dy="0\.000000")>(KeeSync Server)</tspan>'
        r'<tspan (x="[^"]+") dy="[^"]+">([^<]+)</tspan>'
        r'<tspan (x="[^"]+") dy="[^"]+">',
        lambda m: (
            f'<tspan {m.group(1)} class="text-bold" style="font-size:21px">{m.group(2)}</tspan>'
            f'<tspan {m.group(3)} dy="27">{m.group(4)}</tspan>'
            f'<tspan {m.group(5)} dy="20">'
        ),
        svg,
    )

    # 2. Client titles: bold 18px + extra spacing before subtitle line.
    svg = re.sub(
        r'<tspan (x="[^"]+" dy="0\.000000")>(KeeSync App|KeeSync Daemon &amp; UI|KeePassDX|KeePassXC)</tspan>'
        r'<tspan (x="[^"]+") dy="[^"]+">',
        lambda m: (
            f'<tspan {m.group(1)} class="text-bold" style="font-size:18px">{m.group(2)}</tspan>'
            f'<tspan {m.group(3)} dy="25">'
        ),
        svg,
    )

    # 3. Shift centered node icons slightly downward into unused bottom padding so they breathe cleanly.
    def shift_image(match: re.Match) -> str:
        tag = match.group(0)
        y_match = re.search(r'y="([0-9.]+)"', tag)
        if not y_match:
            return tag
        y = float(y_match.group(1))
        # Server icon sits around y=140..170; client leaf icons sit around y>540.
        if 120.0 <= y <= 180.0:
            new_y = y + 24.0
        elif y >= 540.0:
            new_y = y + 14.0
        else:
            return tag
        return re.sub(r'y="[0-9.]+"', f'y="{new_y:.6f}"', tag, count=1)

    svg = re.sub(r"<image [^>]+>", shift_image, svg)
    return svg


def main() -> None:
    path = pathlib.Path(sys.argv[1] if len(sys.argv) > 1 else "docs/architecture.svg")
    path.write_text(polish(path.read_text(encoding="utf-8")), encoding="utf-8")


if __name__ == "__main__":
    main()
