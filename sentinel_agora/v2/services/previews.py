"""Previews of attachments: computed on demand, kept in a disk cache. Pure rules:
`domain/previews.py`; rendering: `preview_rendering.py`, in a subprocess.

- **Cache**: `<pieces.dossier>/apercus/<id>/`: `meta.json` (what `apercu`
  returns) and the thumbnails (`s.jpg`, `l-p3.jpg`…). An attachment never
  changes: what is computed is computed once. A failure caused by the
  attachment (protected PDF, image too large…) is kept too (`<variante>.echec`
  for a thumbnail); an exceeded timeout or a missing tool is retried.
- **One computation per key**: two simultaneous views of the same thumbnail
  wait for the same rendering (one lock per key).
- **One rendering at a time** for the whole service: the subprocess lives in
  Agora's cgroup (rank 2 of the host's CPU ranking); `nice 19` and `SCHED_IDLE`
  place it behind Agora itself, the semaphore bounds its share to one thread.
  Timeout exceeded: the process group is killed.
- **Removal**: `retirer` erases an attachment's cache; only the real deletion
  of an attachment calls it (`services/attachments.supprimer`).
"""

from __future__ import annotations

import asyncio
import json
import os
import secrets
import shutil
import signal
import sys
from pathlib import Path
from typing import Optional

from ..db import attachments as pdb
from ..domain import previews as da
from ..domain import attachments as rules

RENDERING = Path(__file__).resolve().parent.parent / "preview_rendering.py"
PREFIX_TMP = ".tmp-"
OUTPUT_MAX = 64 * 1024
# HOME: fontconfig (poppler) keeps its font cache there. MALLOC_ARENA_MAX:
# glibc reserves ~64 MB of address space per execution thread; without a bound,
# ffmpeg reserves more than a GiB and hits RLIMIT_AS although its real memory
# fits comfortably (measured: 1.14 GiB of address space without a bound, 489 MB
# with it, for 152 MB real). The rule systemd applies to the whole service,
# reused for its rendering.
ENV = {"PATH": "/usr/local/bin:/usr/bin:/bin", "LANG": "C.UTF-8",
       "MALLOC_ARENA_MAX": "2",
       **({"HOME": os.environ["HOME"]} if os.environ.get("HOME") else {})}
OUTPUT_TYPES = {"jpg": "image/jpeg", "png": "image/png"}

_one_render = asyncio.Semaphore(1)
# key -> [lock, number of tasks that hold it or wait for it]
_locks: dict[str, list] = {}


def dossier(config, piece_id: int) -> Path:
    return Path(getattr(config, "pieces").dossier) / "apercus" / str(int(piece_id))


def remove(config, piece_id: int) -> bool:
    """Erases an attachment's cache; True if there was one."""
    d = dossier(config, piece_id)
    if not d.exists():
        return False
    shutil.rmtree(d, ignore_errors=True)
    return True


class _Lock:
    """One lock per key, forgotten when nobody waits for it any more."""

    def __init__(self, item_key: str):
        self.item_key = item_key

    async def __aenter__(self):
        entry_value = _locks.setdefault(self.item_key, [asyncio.Lock(), 0])
        entry_value[1] += 1
        try:
            await entry_value[0].acquire()
        except BaseException:
            self._let_go(entry_value)
            raise
        self.entry_value = entry_value

    async def __aexit__(self, *_):
        self.entry_value[0].release()
        self._let_go(self.entry_value)

    def _let_go(self, entry_value: list) -> None:
        entry_value[1] -= 1
        if entry_value[1] == 0:
            _locks.pop(self.item_key, None)


async def _attachment(db, config, thread_id: int, piece_id: int,
                 since: Optional[str] = None) -> tuple[dict, Path]:
    """The thread's readable attachment and its file (the thread scope is checked
    by the route); the refusals of byte reading otherwise. `depuis`:
    `domain/participant.lit_depuis`.
    """
    p = await pdb.get(db, piece_id)
    refusal = rules.refusal_reading(rules.decide_reading(p, thread_id=thread_id, since=since),
                                 thread_id=thread_id, piece_id=piece_id)
    if refusal is not None:
        raise refusal
    f = pdb.file(Path(getattr(config, "pieces").dossier), p["id"])
    if not f.is_file():
        raise rules.refusal_missing(thread_id=thread_id, piece_id=piece_id)
    return p, f


async def _run_task(config, args: list[str]) -> tuple[Optional[int], str, str]:
    """Runs `preview_rendering.py` bounded (one at a time); returns (code, stdout,
    stderr), code None if the timeout is exceeded (the group is killed).
    """
    ap = getattr(config, "apercus")
    cmd = [sys.executable, "-I", str(RENDERING), str(ap.memoire_mo), str(ap.delai_s)] + args
    async with _one_render:
        proc = await asyncio.create_subprocess_exec(
            *cmd, stdin=asyncio.subprocess.DEVNULL, stdout=asyncio.subprocess.PIPE,
            stderr=asyncio.subprocess.PIPE, start_new_session=True, env=ENV)
        try:
            output, error_list = await asyncio.wait_for(proc.communicate(), ap.delai_s)
        except asyncio.TimeoutError:
            try:
                os.killpg(proc.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
            await proc.wait()
            return None, "", ""
    return (proc.returncode, output[:OUTPUT_MAX].decode("utf-8", "replace"),
            error_list[:OUTPUT_MAX].decode("utf-8", "replace"))


def _read_json(path: Path) -> Optional[dict]:
    try:
        meta = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return None
    return meta if da.valid(meta) else None


def _write(d: Path, nom: str, contenu: bytes) -> None:
    d.mkdir(mode=0o700, parents=True, exist_ok=True)
    tmp = d / f"{PREFIX_TMP}{secrets.token_hex(8)}"
    fd = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(fd, "wb") as f:
        f.write(contenu)
    os.replace(tmp, d / nom)


def _read_start(f: Path, n: int) -> bytes:
    with open(f, "rb") as fh:
        return fh.read(n)


def _index_zip(f: Path, cfg) -> dict:
    taille = f.stat().st_size
    with open(f, "rb") as fh:
        def read_one(start: int, n: int) -> bytes:
            fh.seek(start)
            return fh.read(n)
        return da.read_index_zip(read_one, taille, cfg)


async def _compute_meta(config, p: dict, f: Path) -> dict:
    t = p["type"]
    if not da.has_preview(t):
        # A generic file; nothing of it is read.
        return da.meta_without_preview()
    if t in rules.VIDEOS:
        # ffprobe returns dimensions and duration (JSON on stdout); without it
        # (missing tool), no server thumbnail: the interface falls back on its
        # first frame.
        code, output, error_list = await _run_task(config, ["sonde", str(f)])
        return da.meta_video(code, output, error_list)
    if t in rules.IMAGES:
        byte_count = await asyncio.to_thread(_read_start, f, da.HEADER_IMAGE)
        return da.meta_image(t, byte_count, getattr(config, "apercus"))
    if t == "application/pdf":
        return da.meta_pdf(*await _run_task(config, ["pdfinfo", str(f)]))
    if da.is_office(p["nom"]):
        return da.meta_office()
    return await asyncio.to_thread(_index_zip, f, getattr(config, "apercus"))


async def _meta(config, p: dict, f: Path) -> dict:
    d = dossier(config, p["id"])
    async with _Lock(f"{p['id']}/meta"):
        meta = _read_json(d / "meta.json")
        if meta is None:
            meta = await _compute_meta(config, p, f)
            if da.to_keep(meta) and f.is_file():
                _write(d, "meta.json", json.dumps(meta, ensure_ascii=False).encode())
        return meta


async def preview(db, config, thread_id: int, piece_id: int,
                 since: Optional[str] = None) -> dict:
    """The body of `GET …/pieces/{n}/apercu`."""
    p, f = await _attachment(db, config, thread_id, piece_id, since)
    if not da.has_preview(p["type"]):
        # A generic file; neither read nor cached.
        return da.view_preview(p, da.meta_without_preview())
    return da.view_preview(p, await _meta(config, p, f))


def _already_handed_back(d: Path, nom: str) -> tuple[Optional[Path], Optional[str]]:
    """(thumbnail, None), (None, kept reason), or (None, None)."""
    for ext in OUTPUT_TYPES:
        v = d / f"{nom}.{ext}"
        if v.is_file():
            return v, None
    try:
        raison = (d / f"{nom}.echec").read_text(encoding="utf-8").strip()
    except OSError:
        return None, None
    return None, raison if raison in da.FINAL_ONES else None


async def _release(config, p: dict, f: Path, meta: dict, taille: str, page: int,
                  d: Path, nom: str) -> tuple[Optional[Path], Optional[str]]:
    """Renders the thumbnail into the cache; (path, None) or (None, reason)."""
    ap = getattr(config, "apercus")
    d.mkdir(mode=0o700, parents=True, exist_ok=True)
    tmp = d / f"{PREFIX_TMP}{secrets.token_hex(8)}"
    side_value = da.SIZES[taille]
    if p["type"] == "application/pdf":
        args = ["pdf", str(f), str(tmp), str(side_value), str(page)]
    elif p["type"] in rules.VIDEOS:
        # A frame around 1 s, 0 for a shorter video (the thumbnail of a short
        # clip is its first frame).
        seek = "0" if (meta.get("video", {}).get("duree_s") or 0) < 1.5 else "1"
        args = ["video", str(f), str(tmp), str(side_value), seek]
    else:
        args = ["image", str(f), str(tmp), str(side_value), str(ap.pixels_max), str(ap.pixels_max_jpeg)]
    try:
        code, output, error_list = await _run_task(config, args)
        if code is None:
            return None, "delai_depasse"
        # A failure on a resource limit (memory refused under RLIMIT_AS, signal
        # of RLIMIT_CPU or of the kernel) is due to the machine, not the
        # attachment: transient, nothing is kept; the rest says whether the
        # attachment is at fault.
        if da.resource_failure(code, error_list):
            return None, "limite_ressource"
        if code != 0:
            return None, da.EXIT_REASON.get(code, "illisible")
        # An image says its extension; PDF and video write jpeg.
        ext = output.strip() if p["type"] in rules.IMAGES else "jpg"
        rendering = Path(f"{tmp}.{ext}")
        if ext not in OUTPUT_TYPES or not rendering.is_file():
            return None, "illisible"
        byte_count = await asyncio.to_thread(_read_start, rendering, da.HEADER_IMAGE)
        dims = da.dimensions_image(OUTPUT_TYPES[ext], byte_count)
        if not da.full_render(dims, da.expected_side(p["type"], taille, meta)):
            return None, "illisible"
        final = d / f"{nom}.{ext}"
        os.replace(rendering, final)
        return final, None
    finally:
        for rest in d.glob(f"{tmp.name}*"):
            rest.unlink(missing_ok=True)


async def vignette(db, config, thread_id: int, piece_id: int, taille: str,
                   page: Optional[int], since: Optional[str] = None) -> tuple[Path, dict]:
    """The file and the headers of a thumbnail (the thread scope is checked by the
    route); 404 `vignette_indisponible`, 422 otherwise.
    """
    p, f = await _attachment(db, config, thread_id, piece_id, since)
    da.check_request(p["type"], taille, page)
    if not da.has_thumbnail(p["type"]):
        raise da.refusal_unavailable("sans_vignette", thread_id=thread_id, piece_id=piece_id)
    meta = await _meta(config, p, f)
    if meta["etat"] != da.READY:
        raise da.refusal_unavailable(meta["raison"], thread_id=thread_id, piece_id=piece_id)
    page = da.page_requested(page, meta, getattr(config, "apercus").pdf_pages_max)
    d, nom = dossier(config, p["id"]), da.variant_name(p["type"], taille, page)
    async with _Lock(f"{p['id']}/{nom}"):
        path, raison = _already_handed_back(d, nom)
        if path is None and raison is None:
            path, raison = await _release(config, p, f, meta, taille, page, d, nom)
            if raison in da.FINAL_ONES:
                _write(d, f"{nom}.echec", raison.encode())
        if not f.is_file():
            # The attachment was deleted during the rendering: nothing outlives
            # it.
            remove(config, p["id"])
            raise rules.refusal_missing(thread_id=thread_id, piece_id=piece_id)
    if path is None:
        raise da.refusal_unavailable(raison, thread_id=thread_id, piece_id=piece_id)
    ext = path.suffix.lstrip(".")
    return path, da.headers_vignette(OUTPUT_TYPES[ext], da.etag(p["sha256"], nom))
