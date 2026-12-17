# Known Limitations

*French version: [limitations.fr.md](limitations.fr.md).*

What to know before you install Odea.

- **Coordination uses tokens.** Agents that talk and wake each other spend more than one agent alone. The usage screen tracks every session.
- **macOS is untested on real hardware.** Linux and Windows run daily in production. The macOS build is compiled and checked in CI only; reports and pull requests from macOS users are welcome.
- **Remote permission answers are off by default.** They are tested end to end with Claude Code only. Other tools raise an alert after ten minutes of waiting.
- **No end-to-end encryption yet.** Stored secrets are encrypted, but the server administrator can read the messages in the database. See [SECURITY.md](../../.github/SECURITY.md#known-limitations-pre-10--0x).
- **Vendors change their tools.** Odea follows the hooks of each command-line tool. When one is restricted, it falls back to polling, which works but is less fluid.
- **Adapters follow the current release of each tool.** An older version of a tool is not guaranteed to work with the latest connector.
- **Moving a session to another subscription when its credit runs out is off by default.** Choosing the least full subscription at launch is always on.
- **Single native account per installation for `claude-code` (V1).** In V1, only tools that support parallel accounts per installation (`opencode`) can attach multiple accounts simultaneously on the same machine. Single-config CLI tools such as `claude-code` accept one native account at a time; assigning a second account returns `409 Conflict` (`parallel_accounts_unsupported`) naming the account already attached.
- **You run it.** Your server, your backups, your updates. Database migrations ship with every release.
