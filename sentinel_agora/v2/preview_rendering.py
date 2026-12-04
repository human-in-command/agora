"""Rendering of an attachment preview, in a SUBPROCESS: never in Agora's
process (a crashing C decoder would kill the server). Started by
`services/previews.py` with `python -I <this file> …`: self-contained, standard
library and Pillow only, no import of the package.

The program restricts itself before touching the file: address space
(`RLIMIT_AS`), CPU time (`RLIMIT_CPU`), `nice 19` and `SCHED_IDLE` (it runs behind
Agora, whose cgroup it shares). The limits survive `exec`: for a PDF it then hands
over to poppler, for a video to ffmpeg (a frame around 1 s, the thumbnail of the
attachment; ffprobe first for its dimensions and duration).

    preview_rendering.py <memory_mb> <cpu_s> pdfinfo <pdf>
    preview_rendering.py <memory_mb> <cpu_s> pdf <pdf> <output> <side> <page>
    preview_rendering.py <memory_mb> <cpu_s> image <image> <output> <side> <max_pixels> <max_pixels_jpeg>
    preview_rendering.py <memory_mb> <cpu_s> sonde <video>
    preview_rendering.py <memory_mb> <cpu_s> video <video> <output> <side> <seek_s>

`<output>` is a path without extension. `image` writes `<output>.jpg` (or `.png`
for a transparent image) and prints the extension; `pdf` lets `pdftoppm` write
`<output>.jpg`; `video` lets `ffmpeg` write `<output>.jpg`. Exit codes: 0, or
those of `SORTIES`.
"""

import os
import resource
import sys

# Exit codes read by `services/previews.py` (domain/previews.RAISON_DE_SORTIE).
RENDERING_MISSING = 3
TOO_LARGE = 4
UNREADABLE = 5
SORTIES = {RENDERING_MISSING: "rendu_absent", TOO_LARGE: "trop_grande", UNREADABLE: "illisible"}

QUALITY = 80
# A video thumbnail: one jpeg frame, ffmpeg quality 4.
VIDEO_QUALITY = 4


def throttle(memoire_mo: int, cpu_s: int) -> None:
    resource.setrlimit(resource.RLIMIT_AS, (memoire_mo << 20, memoire_mo << 20))
    resource.setrlimit(resource.RLIMIT_CPU, (cpu_s, cpu_s + 1))
    resource.setrlimit(resource.RLIMIT_CORE, (0, 0))
    os.nice(19)
    try:
        os.sched_setscheduler(0, os.SCHED_IDLE, os.sched_param(0))
    except (AttributeError, OSError):
        pass


def hand_over(program: str, args: list) -> None:
    try:
        os.execvp(program, [program] + args)
    except FileNotFoundError:
        sys.exit(RENDERING_MISSING)


def image(entry_value: str, output: str, side_value: int, pixels_max: int, pixels_max_jpeg: int) -> str:
    try:
        from PIL import Image
    except ImportError:
        sys.exit(RENDERING_MISSING)
    T = Image.Transpose
    # EXIF orientation (tag 0x0112) -> the operation that straightens the image.
    ORIENTATIONS = {2: T.FLIP_LEFT_RIGHT, 3: T.ROTATE_180, 4: T.FLIP_TOP_BOTTOM,
                    5: T.TRANSPOSE, 6: T.ROTATE_270, 7: T.TRANSVERSE, 8: T.ROTATE_90}
    Image.MAX_IMAGE_PIXELS = max(pixels_max, pixels_max_jpeg)
    try:
        with Image.open(entry_value) as im:
            largeur, height = im.size
            cap = pixels_max_jpeg if im.format == "JPEG" else pixels_max
            if largeur * height > cap:
                sys.exit(TOO_LARGE)
            if im.format == "JPEG":
                im.draft("RGB", (side_value, side_value))
            # Every full-size copy counts double under RLIMIT_AS: reduce first, then rotate and
            # convert, on the thumbnail.
            orientation = im.getexif().get(0x0112, 1)
            transparent_flag = im.mode in ("RGBA", "LA", "PA") or \
                (im.mode == "P" and "transparency" in im.info)
            mode = "RGBA" if transparent_flag else "RGB"
            if im.mode in ("P", "1"):
                # A palette would be reduced by nearest neighbour: converted first (1 byte per
                # pixel at the start, the copy stays bounded).
                im = im.convert(mode)
            im.thumbnail((side_value, side_value), Image.Resampling.LANCZOS)
            if orientation in ORIENTATIONS:
                im = im.transpose(ORIENTATIONS[orientation])
            if im.mode != mode:
                im = im.convert(mode)
            ext = "png" if transparent_flag else "jpg"
            if transparent_flag:
                im.save(f"{output}.png", "PNG", optimize=True)
            else:
                im.save(f"{output}.jpg", "JPEG", quality=QUALITY, optimize=True)
            return ext
    except Image.DecompressionBombError:
        sys.exit(TOO_LARGE)
    except (OSError, ValueError, SyntaxError, MemoryError, EOFError):
        sys.exit(UNREADABLE)


def main(argv: list) -> None:
    memoire_mo, cpu_s, operation = int(argv[0]), int(argv[1]), argv[2]
    throttle(memoire_mo, cpu_s)
    if operation == "pdfinfo":
        hand_over("pdfinfo", [argv[3]])
    elif operation == "pdf":
        entry_value, output, side_value, page = argv[3], argv[4], int(argv[5]), int(argv[6])
        hand_over("pdftoppm", ["-f", str(page), "-l", str(page), "-singlefile",
                                    "-jpeg", "-jpegopt", f"quality={QUALITY}",
                                    "-scale-to", str(side_value), entry_value, output])
    elif operation == "image":
        print(image(argv[3], argv[4], int(argv[5]), int(argv[6]), int(argv[7])))
    elif operation == "sonde":
        # Video dimensions and duration: JSON on stdout, read back by the service. (ffprobe
        # has no -nostdin option; the service already starts the subprocess with stdin
        # closed.)
        hand_over("ffprobe", ["-v", "error", "-select_streams", "v:0",
                                   "-show_entries", "stream=width,height",
                                   "-show_entries", "format=duration", "-of", "json",
                                   argv[3]])
    elif operation == "video":
        # One frame around <seek_s> (usually 1 s; 0 for a shorter video), longest side
        # bounded to <side>, never upscaled. Single-threaded (within `RLIMIT_AS`): the
        # buffers of a multithreaded encoder do not fit under the memory limit.
        entry_value, output, side_value, seek = argv[3], argv[4], int(argv[5]), argv[6]
        hand_over("ffmpeg", ["-nostdin", "-v", "error", "-ss", seek, "-i", entry_value,
                                  "-filter_threads", "1", "-threads", "1",
                                  "-frames:v", "1", "-vf",
                                  f"scale='if(gt(iw,ih),min(iw,{side_value}),-2)':"
                                  f"'if(gt(iw,ih),-2,min(ih,{side_value}))'",
                                  "-q:v", str(VIDEO_QUALITY), "-y", f"{output}.jpg"])
    else:
        sys.exit(2)


if __name__ == "__main__":
    main(sys.argv[1:])
