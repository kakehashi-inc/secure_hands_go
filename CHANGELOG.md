# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/),
and this project adheres to [Semantic Versioning](https://semver.org/).

## [Unreleased]

### Added

- `setup` creates a new installation in the data directory, asking for the public URL, how the server is reached (directly or behind a reverse proxy), the listen address and port, an optional TLS certificate, the site name, the default language and time zone (taken from the operating system) and the encryption policies. Every answer can also be given as an argument, so setup can run without questions in scripts.
- Running `setup` again on an installation shows the current values and changes them while the server is stopped; the database is backed up first, nothing is saved when nothing changes, and a change of the public URL asks for confirmation (or `-y`). The key file is never replaced.
- When setup fails or is cancelled, it removes everything it created, so it can simply be run again.
- Setup warns when the public URL does not use HTTPS or has a path, and when the TLS certificate expires within 30 days or does not match the public URL.
- Setup and the server warn when the TLS private key file can be read by other users; the server still starts.
- A warning is printed at start while no active administrator exists.
- The web interface, the API and a `/healthz` health check are served on a single port (default `127.0.0.1:8080`), set with `--listen` and `--port`.
- `service stop`, `service status` and `service reload` reach the running server only through a local socket in the data directory, never over the network.
- The server and the commands refuse to use a data directory or key file that other users can access, and print the command that fixes the permissions.
- Every command accepts `-q` to print only the result and `--json` to print the result, warnings and errors as JSON.
- Running from source with `go run` requires `--data-dir`, so that no data is written into a temporary build directory.
- Before an upgrade changes the database, a backup of it is saved in the `backups` folder of the data directory; the three newest are kept. The upgrade stops without changing anything when there is not enough free disk space for the backup.
- A data directory path that contains `?` or `#` is rejected with a clear message.
- The server refuses to start when `secret.key` does not belong to the database or lacks keys that the database needs, and asks you to restore the matching key file from your backup; it never creates a new key for an existing installation. A missing or unreadable key file stops the server and setup before they upgrade or back up the database.
- Settings are checked when saved and when read: a saved value that is no longer valid is reported and replaced by its default, an invalid `server.*` value stops the server with a message naming the setting, and settings changed by a command are picked up by the running server within about two seconds.
- A warning is printed at start when the public URL does not use HTTPS.
- Time zone names in settings follow the IANA time zone database bundled with the program, so they work even on systems without time zone data.
- The server can run under a sub-path of a domain (for example `https://example.org/share`) by including the path in the public URL; visiting the sub-path without a trailing slash redirects to it.
- Setting a certificate file and a key file makes the server use HTTPS with HTTP/2. Renewed certificate files are picked up without a restart, within a minute or right away with `service reload`; a broken renewal keeps the previous certificate in use and prints a warning.
- Pages are served with strict security headers, including HSTS when the public URL uses HTTPS, and ask search engines not to index the site.
- Requests from other websites that would change data are rejected.
- Pages open in the language of the browser when it is one of the 15 supported languages, and in English otherwise. The browser tab title and link previews show the site name and the kind of page.
- Browsers that cannot run the web interface, or have JavaScript turned off, see a message asking to use a current browser.
- The web interface can be installed as an app under the site name.
- Static files are sent compressed when the browser accepts it, and files that have not changed are not downloaded again. Their content types do not depend on the MIME settings of the host, so the web interface also loads on systems that map `.js` to another type.
- The server writes its own log files in the `logs` folder of the data directory, one folder per kind of log, with a new file each day. They are kept for a number of days that can be set per kind, and older files are deleted automatically.
- When a log file cannot be written (for example because the disk is full), the server keeps running, prints a warning at most every 10 minutes and shows how many lines were lost in `service status`.
- When the server stops because of an error after it has taken the data directory (for example a port in use or a wrong key file), the reason is also written to the error log file.
- IP addresses in the access and audit records are cleared, and the records themselves deleted, automatically after the retention periods set in the settings.
- `service status` shows when the server next has scheduled work to do. While idle, the server does no background work and writes nothing to disk.
- Pages follow the light or dark appearance of the operating system and switch as soon as it changes, including the browser's address bar color.
- Pages shown in a language other than Japanese or English say at the bottom that they are machine translated.
- SecureHands is licensed under the Apache License 2.0. `licenses` prints the license, the NOTICE and the licenses of the third-party software included in SecureHands (`--file license`, `notice` or `third-party` prints one of them), and the site serves the same texts at `/legal/LICENSE.txt`, `/legal/NOTICE.txt` and `/legal/THIRD_PARTY_LICENSES.txt`.
- Each release archive contains the executable together with the license, the NOTICE and the third-party licenses, and a `SHA256SUMS` file next to the archives lets you verify a download.
- Security vulnerabilities can be reported privately through GitHub; `SECURITY.md` describes the process, the response times and the format of API keys for secret scanners.
