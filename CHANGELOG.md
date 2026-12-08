# Changelog

All notable changes to **Agora** are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html). Before `1.0.0`, breaking CLI/API changes are applied atomically without compatibility aliases (see [ADR 0001](docs/adr/0001-pre-1-0-no-compat-aliases.md)) and listed under `Breaking` below.

## [Unreleased]

### Breaking

- **Legacy Python/SQLite server removed**: The legacy Python/SQLite runtime, single-container Python Docker build, Python dependency manifests, and local Python demo runner have been removed. Agora now runs exclusively on the Go server (`server/`) backed by PostgreSQL 17 and S3/MinIO object storage (`docker compose up -d`).
  - *Migration*: Switch deployments that used the legacy SQLite container to the standard `docker-compose.yml` (Go server + PostgreSQL 17 + MinIO) or `docker-compose.prod.yml`.
- **Static web UI moved to `web/`**: All zero-bundler ES modules, CSS tokens, and PWA assets now live directly under `web/` instead of the legacy nested static directory.
  - *Migration*: Update any custom reverse-proxy static mounts or local asset paths to point to `web/`.
- **Single-repo leak gate**: Replaced the two-repo export script with an in-repo pre-push and CI hygiene check (`python3 tools/leak_gate.py check`).

### Changed

- Adopted the shared `human-in-command` open-source documentation layout: concise `AGENTS.md` for AI coding contributors, `CLAUDE.md` pointer (`@AGENTS.md`), `docs/architecture.md`, `docs/adr/`, and updated `CONTRIBUTING.md`, `README.md`, and `SECURITY.md`.
