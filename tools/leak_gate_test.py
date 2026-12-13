"""Unit tests for tools/leak_gate.py.

Sensitive-looking test strings are assembled from pieces so this file itself passes the leak gate.
"""
from __future__ import annotations

import importlib.util
import os
import tempfile
import unittest
import zlib
from pathlib import Path
from unittest import mock

GATE_PATH = Path(__file__).resolve().parent / "leak_gate.py"
_spec = importlib.util.spec_from_file_location("leak_gate", GATE_PATH)
assert _spec is not None and _spec.loader is not None
lg = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(lg)


def make_png(*chunks: tuple[bytes, bytes]) -> bytes:
    def chunk(kind: bytes, data: bytes = b"") -> bytes:
        return len(data).to_bytes(4, "big") + kind + data + zlib.crc32(kind + data).to_bytes(4, "big")

    return (
        b"\x89PNG\r\n\x1a\n"
        + chunk(b"IHDR", bytes(13))
        + b"".join(chunk(k, d) for k, d in chunks)
        + chunk(b"IEND")
    )


def make_jpeg_segment(marker: int, payload: bytes) -> bytes:
    length = len(payload) + 2
    return b"\xff\xd8" + bytes([0xFF, marker]) + length.to_bytes(2, "big") + payload + b"\xff\xda\x00\x02"


def make_webp(chunk_id: bytes, payload: bytes) -> bytes:
    pad = b"\x00" if len(payload) & 1 else b""
    body = b"WEBP" + chunk_id + len(payload).to_bytes(4, "little") + payload + pad
    return b"RIFF" + len(body).to_bytes(4, "little") + body


class TestRule1Generic(unittest.TestCase):
    def test_secret_and_lan_patterns(self) -> None:
        cases = (
            ("-----BEGIN " + "RSA PRIVATE KEY-----", "private key"),
            ("-----BEGIN " + "OPENSSH PRIVATE KEY-----", "private key"),
            ("token = gh" + "p_" + "a" * 30, "github token"),
            ("token = gh" + "o_" + "b" * 25, "github token"),
            ("token = github_" + "pat_" + "c" * 30, "github token"),
            ("AK" + "IA" + "ABCDEFGHIJKLMNOP", "aws key"),
            ("Authorization: Bea" + "rer " + "x" * 30, "bearer secret"),
            ("http://192" + ".168.1.20:8080/", "lan address"),
            ("see fil " + "3583", "thread reference"),
            ("fils n° " + "1234", "thread reference"),
            ("msg " + "142714", "message reference"),
            ("msgs " + "10000", "message reference"),
        )
        for line, category in cases:
            self.assertIn(category, lg.check_line(line), line)

    def test_lan_ranges_and_lookalikes(self) -> None:
        # Addresses are assembled from pieces so this file itself passes the gate.
        flagged = (
            ("http://10" + ".0.0.1:8080/", "lan address"),
            ("gateway 10" + ".42.7.255/db", "lan address"),
            ("prefix 10" + ".0.0.0/8 reserved", "lan address"),
            ("host 172" + ".16.0.5:5432", "lan address"),
            ("host 172" + ".31.255.254", "lan address"),
            ("prefix 172" + ".16.0.0/12 reserved", "lan address"),
            ("router f" + "d00::1 up", "lan address"),
            ("ula F" + "Dab:1234:5678::9abc/64", "lan address"),
            ("link f" + "c00::abcd", "lan address"),
            ("v6 f" + "d00:1:2:3:4:5:6:7 full", "lan address"),
        )
        for line, category in flagged:
            self.assertIn(category, lg.check_line(line), line)

        clean = (
            "upgrade to version 10.1.2",
            "chain 10.1.2.3.4 is a build id",
            "chain 2.10.0.0.1 is a build id",
            "public 8.8.8.8, 1.2.3.4 and 11.0.0.1",
            "public 172.32.0.1, 172.15.0.1 and 172.160.1.2",
            "public 192.169.1.1",
            "link-local fe80::1",
            "documentation prefix fc00::/7",
            "documentation prefix fd00::/8",
            "out of range fd::1 and fdaa::x",
            "hex color #fc00aa",
            "uuid fd00-1234 not an address",
        )
        for line in clean:
            self.assertEqual(lg.check_line(line), set(), line)

    def test_fictional_examples_and_plain_text(self) -> None:
        clean_lines = (
            "fil 12 msg 3",
            "fils 15",
            "fil 100 and msg 340",
            "fil 999 and msg 5913",
            "msg 1000",
            "UTF-8 and ISO-8601",
            "file 1234",
            "Authorization: Bearer short",
            "http://127.0.0.1:7820/healthz",
            "a plain sentence",
        )
        for line in clean_lines:
            self.assertEqual(lg.check_line(line), set(), line)

    def test_forbidden_filenames(self) -> None:
        forbidden = (
            "data/store.db",
            "data/store.db-wal",
            "data/store.db-shm",
            "data/store.sqlite",
            "data/store.sqlite3",
            "conf/prod.env",
            "conf/.env",
            "conf/.env.local",
            "certs/server.pem",
            "certs/server.key",
            "AGENT.local.md",
            "sub/CLAUDE.local.md",
            ".mcp.json",
            "config/agora.yaml",
            "config/annuaire.yaml",
            "logs/run.log",
            "logs/transcript.jsonl",
            "demo/capture.mp4",
            "docs/report.pdf",
        )
        for path in forbidden:
            self.assertEqual(lg.check_file_kind(path, b"x"), (["forbidden file"], False), path)

        # *.jsonl is allowed only under a testdata/ directory segment, and still text-checked.
        self.assertEqual(
            lg.check_file_kind("connector/internal/tools/codex/testdata/sample.jsonl", b'{"ok":true}\n'),
            ([], True),
        )
        self.assertEqual(
            lg.check_file_kind("testdata/sample.jsonl", b'{"ok":true}\n'),
            ([], True),
        )
        self.assertEqual(
            lg.check_file_kind("testdata.jsonl", b'{"ok":true}\n'),
            (["forbidden file"], False),
        )

    def test_allowed_asset_directories_and_limits(self) -> None:
        clean_png = make_png()
        for allowed in (
            "web/pwa/icons/icon-192.png",
            "web/fonts/geist.woff2",
            "docs/screenshots/threads-dark.png",
            "site/assets/network.jpg",
        ):
            data = clean_png if allowed.endswith(".png") else b"fontdata"
            self.assertEqual(lg.check_file_kind(allowed, data), ([], False), allowed)

        for disallowed in ("img/x.png", "docs/other/shot.png", "static/font.woff2", "site/root.ico"):
            self.assertEqual(
                lg.check_file_kind(disallowed, clean_png),
                (["asset outside allowed directories"], False),
                disallowed,
            )

        oversized = b"x" * (lg.ASSET_MAX_BYTES + 1)
        findings, check_text = lg.check_file_kind("site/assets/huge.png", oversized)
        self.assertFalse(check_text)
        self.assertEqual(len(findings), 1)
        self.assertTrue(findings[0].startswith("asset over "))

        self.assertEqual(lg.check_file_kind("a/b.bin", b"ab\x00cd"), (["binary file"], False))
        self.assertEqual(lg.check_file_kind("README.md", b"plain text"), ([], True))

    def test_vendor_skips_size_metadata_and_text_checks(self) -> None:
        secret_like = ("token = gh" + "p_" + "a" * 30).encode("utf-8")
        self.assertEqual(lg.check_blob("web/vendor/three.min.js", secret_like), [])
        dirty_png = make_png((b"tEXt", b"Author\x00someone"))
        self.assertEqual(lg.check_blob("web/vendor/sprite.png", dirty_png), [])
        oversized = b"x" * (lg.ASSET_MAX_BYTES + 1)
        self.assertEqual(lg.check_blob("web/vendor/bundle.woff2", oversized), [])
        # Forbidden filenames remain forbidden even under web/vendor/.
        self.assertEqual(
            lg.check_file_kind("web/vendor/.env", b"SECRET=1"),
            (["forbidden file"], False),
        )
        # Markdown provenance/docs under web/vendor/ must still be text-checked.
        self.assertEqual(
            lg.check_file_kind("web/vendor/lecteurs/PROVENANCE.md", b"# Provenance\n"),
            ([], True),
        )
        self.assertEqual(
            lg.check_blob("web/vendor/lecteurs/PROVENANCE.md", secret_like),
            [(1, "github token")],
        )

    def test_image_metadata(self) -> None:
        self.assertEqual(
            lg.image_metadata(make_png((b"tEXt", b"Prompt\x00hello"), (b"zTXt", b"x"), (b"iTXt", b"y"), (b"eXIf", b"MM"))),
            ["png tEXt", "png zTXt", "png iTXt", "png eXIf"],
        )
        self.assertEqual(lg.image_metadata(make_png((b"IDAT", b"\x00" * 8))), [])

        self.assertEqual(lg.image_metadata(make_jpeg_segment(0xE1, b"Exif\x00\x00")), ["jpeg Exif"])
        self.assertEqual(
            lg.image_metadata(make_jpeg_segment(0xE1, b"http://ns.adobe.com/xap/1.0/\x00<x/>")),
            ["jpeg XMP"],
        )
        self.assertEqual(lg.image_metadata(make_jpeg_segment(0xFE, b"created by tool")), ["jpeg comment"])
        self.assertEqual(lg.image_metadata(make_jpeg_segment(0xE0, b"JFIF\x00")), [])

        self.assertEqual(lg.image_metadata(make_webp(b"EXIF", b"MM")), ["webp EXIF"])
        self.assertEqual(lg.image_metadata(make_webp(b"XMP ", b"<x/>")), ["webp XMP"])
        self.assertEqual(lg.image_metadata(make_webp(b"VP8 ", b"\x00\x00")), [])

        dirty = make_png((b"tEXt", b"Software\x00editor"))
        self.assertEqual(
            lg.check_file_kind("docs/screenshots/shot.png", dirty),
            (["image metadata: png tEXt"], False),
        )


class TestRule2MachineIdentity(unittest.TestCase):
    def test_identity_matching(self) -> None:
        bl = lg.Blacklist(username="jdoe", hostname="workstation", home_paths=["/home/jdoe"])
        self.assertIn("local username", lg.check_line("created by jdoe", bl))
        self.assertEqual(lg.check_line("created by jdoeson", bl), set())
        # Hostname matches only in network/path context (://host, host:port, /host/).
        self.assertIn("local hostname", lg.check_line("https://workstation/api", bl))
        self.assertIn("local hostname", lg.check_line("http://workstation.lan:7820", bl))
        self.assertIn("local hostname", lg.check_line("connect to workstation:8080", bl))
        self.assertIn("local hostname", lg.check_line("path /srv/workstation/data", bl))
        self.assertEqual(lg.check_line("workstation.go", bl), set())
        self.assertEqual(lg.check_line("a workstation fixture", bl), set())
        self.assertEqual(lg.check_line("assert.match(e, /workstation/);", bl), set())
        self.assertEqual(lg.check_line("https://workstation-other/api", bl), set())
        self.assertIn("local home path", lg.check_line("path=/home/jdoe/app", bl))
        # Commit metadata checks home path and hostname, but skips username.
        self.assertEqual(lg.check_line("jdoe <jdoe@example.com>", bl, metadata=True), set())
        self.assertEqual(lg.check_line("https://workstation/api", bl, metadata=True), {"local hostname"})
        self.assertEqual(lg.check_line("built on workstation:8080", bl, metadata=True), {"local hostname"})
        self.assertEqual(lg.check_line("from /home/jdoe/repo", bl, metadata=True), {"local home path"})
        # Never leak values in repr.
        rendered = repr(bl).lower()
        self.assertNotIn("jdoe", rendered)
        self.assertNotIn("workstation", rendered)

    def test_short_or_localhost_ignored(self) -> None:
        bl = lg.Blacklist(username="bob", hostname="localhost", home_paths=["/tmp"])
        self.assertEqual(lg.check_line("bob on http://localhost:8080 in /tmp", bl), set())

        bl_short_host = lg.Blacklist(username="alice", hostname="box", home_paths=[])
        self.assertEqual(lg.check_line("http://box:8080/api", bl_short_host), set())
        self.assertEqual(lg.check_line("alice", bl_short_host), {"local username"})


class TestRule3PersonalTermsAndCI(unittest.TestCase):
    def test_read_terms_and_files_flag(self) -> None:
        raw = (
            "# comment\n"
            "\n"
            "internal host\t(?i)\\bbrumaire\\b\n"
            "ticket key\t\\bPRJ-\\d+\tfiles\n"
        )
        terms = lg.read_terms(raw)
        self.assertEqual([(t[0], t[2]) for t in terms], [("internal host", False), ("ticket key", True)])

        bl = lg.Blacklist(terms=terms)
        self.assertEqual(lg.check_line("deploy to Brumaire", bl), {"internal host"})
        self.assertEqual(lg.check_line("deploy to Brumaire", bl, metadata=True), {"internal host"})
        self.assertEqual(lg.check_line("PRJ-42: fix", bl, metadata=False), {"ticket key"})
        self.assertEqual(lg.check_line("PRJ-42: fix", bl, metadata=True), set())
        self.assertEqual(lg.check_path("docs/PRJ-42.md", bl), {"ticket key"})

        for invalid in ("no-tab-here", "bad\t(unclosed"):
            with self.assertRaises(ValueError):
                lg.read_terms(invalid)

    def test_ci_mode_and_external_terms_file(self) -> None:
        messages: list[str] = []
        self.assertIsNone(lg.build_blacklist(ci=True, terms_arg=None, say=messages.append))

        with tempfile.TemporaryDirectory() as tmp:
            terms_file = os.path.join(tmp, "terms.txt")
            with open(terms_file, "w", encoding="utf-8") as fh:
                fh.write("codename\t\\bquasar99\\b\n")

            bl_ci_terms = lg.build_blacklist(ci=True, terms_arg=terms_file, say=messages.append)
            assert bl_ci_terms is not None
            self.assertIsNone(bl_ci_terms.username_rx)
            self.assertIsNone(bl_ci_terms.hostname_rx)
            self.assertEqual(lg.check_line("project quasar99", bl_ci_terms), {"codename"})

            missing = os.path.join(tmp, "does-not-exist.txt")
            with self.assertRaises(SystemExit):
                lg.build_blacklist(ci=False, terms_arg=missing, say=messages.append)

            env_bl = lg.build_blacklist(
                ci=False,
                terms_arg=None,
                say=messages.append,
                env={"AGORA_PERSONAL_TERMS_FILE": terms_file},
            )
            assert env_bl is not None
            self.assertEqual(lg.check_line("project quasar99", env_bl), {"codename"})


class TestAllowlistCommitAndPrePush(unittest.TestCase):
    def test_allowlist(self) -> None:
        raw = "# comment\nsite/*.html\t<a>Brumaire</a>\nmalformed_without_tab\n"
        allowances = lg.read_allowances(raw)
        self.assertEqual(allowances, [("site/*.html", "<a>Brumaire</a>")])

        terms = lg.read_terms("internal host\t(?i)\\bbrumaire\\b\n")
        bl = lg.Blacklist(terms=terms)
        self.assertEqual(lg.check_blob("site/index.html", b"<p><a>Brumaire</a></p>", bl, allowances), [])
        self.assertEqual(
            lg.check_blob("docs/guide.md", b"ok\n<a>Brumaire</a>\n", bl, allowances),
            [(2, "internal host")],
        )
        allow_content = b"# reason\nsite/*.html\t<a>Brumaire</a>\n"
        self.assertEqual(lg.check_blob(lg.ALLOW_PATH, allow_content, bl, []), [])
        self.assertEqual(
            lg.check_blob(lg.ALLOW_PATH, allow_content + b"# brumaire\n", bl, []),
            [(3, "internal host")],
        )

    def test_commit_metadata_check(self) -> None:
        terms = lg.read_terms("codename\t(?i)\\bbrumaire\\b\nticket\t\\bPRJ-\\d+\tfiles\n")
        bl = lg.Blacklist(username="jdoe", hostname="workstation", home_paths=["/home/jdoe"], terms=terms)
        fields = [
            ("author", "jdoe <jdoe@example.com>"),
            ("committer", "Builder <https://workstation/ci>"),
            ("message", "PRJ-99: deploy to brumaire from /home/jdoe"),
        ]
        self.assertEqual(
            lg.check_commit("deadbeef", fields, bl),
            [
                ("committer", "local hostname"),
                ("message", "codename"),
                ("message", "local home path"),
            ],
        )

    def test_pre_push_stdin_and_hook(self) -> None:
        zero = "0" * 40
        stdin = (
            f"refs/heads/main {'a' * 40} refs/heads/main {zero}\n"
            f"(delete) {zero} refs/heads/old {'b' * 40}\n"
            f"refs/heads/feat {'c' * 40} refs/heads/feat {'d' * 40}\n"
        )
        self.assertEqual(lg.parse_pre_push(stdin), [("a" * 40, zero), ("c" * 40, "d" * 40)])
        self.assertIn('leak_gate.py" pre-push', lg.HOOK)
        self.assertIn("AGORA_SKIP_LEAK_GATE", lg.HOOK)
        self.assertIn('leak_gate.py" commit-msg "$1"', lg.COMMIT_MSG_HOOK)
        self.assertIn("AGORA_SKIP_LEAK_GATE", lg.COMMIT_MSG_HOOK)

    def test_co_authored_by_commit_message_only(self) -> None:
        variants = (
            "feat: sample\n\nCo-Authored-By: Alice <alice@example.com>\n",
            "feat: sample\n\nco-authored-by: Bob <bob@example.com>\n",
            "feat: sample\n\nCO-AUTHORED-BY: Carol <carol@example.com>\n",
            "feat: sample\n\n  Co-authored-By : Dave <dave@example.com>\n",
        )
        for msg in variants:
            self.assertIn("co-authored-by-trailer", lg.check_commit_message(msg), msg)
            self.assertEqual(
                lg.check_commit("deadbeef", [("message", msg)]),
                [("message", "co-authored-by-trailer")],
                msg,
            )

        # Normal commit messages (including prose mentioning the trailer mid-line) pass.
        clean_messages = (
            "feat: add commit-msg hook\n\nReject Co-Authored-By trailers in commit messages.\n",
            "fix: handle empty trailers cleanly\n",
        )
        for msg in clean_messages:
            self.assertEqual(lg.check_commit_message(msg), [], msg)
            self.assertEqual(lg.check_commit("deadbeef", [("message", msg)]), [], msg)

        # Blobs and plain line checks are unaffected so code, tests, and docs never self-block.
        trailer_line = "Co-Authored-By: Alice <alice@example.com>"
        self.assertEqual(lg.check_line(trailer_line), set())
        self.assertEqual(lg.check_blob("tools/leak_gate.py", (trailer_line + "\n").encode("utf-8")), [])
        self.assertEqual(lg.check_blob("docs/guide.md", (trailer_line + "\n").encode("utf-8")), [])

    def test_strip_commit_msg_comments_and_scissors(self) -> None:
        raw = (
            "feat: add guardrail\n"
            "\n"
            "# Please enter the commit message for your changes.\n"
            "# Co-Authored-By: Commented <comment@example.com>\n"
            "Body line kept.\n"
            "# ------------------------ >8 ------------------------\n"
            "# Do not modify or remove the line above.\n"
            "diff --git a/tools/leak_gate_test.py b/tools/leak_gate_test.py\n"
            "Co-Authored-By: DiffLine <diff@example.com>\n"
        )
        cleaned = lg.strip_commit_msg_comments(raw)
        self.assertEqual(cleaned, "feat: add guardrail\n\nBody line kept.")
        self.assertEqual(lg.check_commit_message(cleaned), [])

    def test_commit_msg_subcommand_and_file_check(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            bad_file = os.path.join(tmp, "COMMIT_EDITMSG_BAD")
            with open(bad_file, "w", encoding="utf-8") as fh:
                fh.write("fix: sample\n\nCo-authored-by: Bot <bot@example.com>\n")
            out: list[str] = []
            self.assertEqual(lg.run_commit_msg(bad_file, out.append), 1)
            self.assertTrue(any("co-authored-by-trailer" in line for line in out))
            self.assertEqual(lg.main(["commit-msg", bad_file]), 1)

            ok_file = os.path.join(tmp, "COMMIT_EDITMSG_OK")
            with open(ok_file, "w", encoding="utf-8") as fh:
                fh.write(
                    "chore: document Co-Authored-By policy\n"
                    "\n"
                    "# Co-Authored-By: Ignored Comment <a@example.com>\n"
                    "# ------------------------ >8 ------------------------\n"
                    "Co-Authored-By: Ignored Diff <b@example.com>\n"
                )
            out_ok: list[str] = []
            self.assertEqual(lg.run_commit_msg(ok_file, out_ok.append), 0)
            self.assertEqual(out_ok, [])
            self.assertEqual(lg.main(["commit-msg", ok_file]), 0)

            missing = os.path.join(tmp, "MISSING_MSG")
            out_missing: list[str] = []
            self.assertEqual(lg.run_commit_msg(missing, out_missing.append), 2)

    def test_install_hook_installs_pre_push_and_commit_msg(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            hooks_dir = os.path.join(tmp, ".git", "hooks")
            messages: list[str] = []
            with mock.patch.object(lg, "git", return_value=(hooks_dir + "\n").encode()):
                self.assertEqual(lg.install_hook(tmp, force=False, say=messages.append), 0)
                pre_push = os.path.join(hooks_dir, "pre-push")
                commit_msg = os.path.join(hooks_dir, "commit-msg")
                self.assertTrue(os.path.exists(pre_push))
                self.assertTrue(os.path.exists(commit_msg))
                with open(commit_msg, encoding="utf-8") as fh:
                    self.assertEqual(fh.read(), lg.COMMIT_MSG_HOOK)
                # Idempotent second run.
                self.assertEqual(lg.install_hook(tmp, force=False, say=messages.append), 0)
                # Foreign commit-msg hook blocks without --force, replaced with --force.
                with open(commit_msg, "w", encoding="utf-8") as fh:
                    fh.write("#!/bin/sh\necho custom\n")
                self.assertEqual(lg.install_hook(tmp, force=False, say=messages.append), 2)
                self.assertEqual(lg.install_hook(tmp, force=True, say=messages.append), 0)
                with open(commit_msg, encoding="utf-8") as fh:
                    self.assertEqual(fh.read(), lg.COMMIT_MSG_HOOK)

        repo_hook = GATE_PATH.parent.parent / ".githooks" / "commit-msg"
        self.assertTrue(repo_hook.is_file())
        hook_text = repo_hook.read_text(encoding="utf-8")
        self.assertIn("AGORA_SKIP_LEAK_GATE", hook_text)
        self.assertIn('leak_gate.py" commit-msg "$1"', hook_text)


if __name__ == "__main__":
    unittest.main()
