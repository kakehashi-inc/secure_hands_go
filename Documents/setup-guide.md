# Setup guide - SecureHands

How to set up a SecureHands server, start it and sign in.

## 1. What you need

- **Operating system**: Linux, macOS 13 or later, or Windows 10 (1903) or later, on Intel / AMD (amd64) or ARM (arm64).
- **Memory**: 1 GiB or more is recommended.
- **Disk**: a local disk. The data cannot be on a network drive such as NFS.
- **Public URL**: the URL that people open in their browsers, such as `https://files.example.org`.
- **HTTPS certificate**: if the server faces the network directly, prepare the certificate and private key files (PEM). With a reverse proxy, configure them on the proxy.

You do not need a database or any other software.

## 2. Install the executable

1. From the [releases page](https://github.com/kakehashi-inc/secure_hands_go/releases), download `secure_hands_<version>_<os>_<arch>.zip` for your operating system and `SHA256SUMS`.
2. Check that the zip is intact. The value shown must match the line of the same file name in `SHA256SUMS`.

   | Operating system | Command |
   | --- | --- |
   | Linux | `sha256sum <zip file>` |
   | macOS | `shasum -a 256 <zip file>` |
   | Windows (PowerShell) | `Get-FileHash -Algorithm SHA256 <zip file>` |

3. Extract it to a folder that the user running the server can write to. The data is stored in the `data` folder next to the executable.

macOS and Windows may refuse to start an executable downloaded with a browser. If so, run this in the extracted folder:

- macOS: `xattr -d com.apple.quarantine secure_hands`
- Windows (PowerShell): `Unblock-File .\secure_hands.exe`

The examples below are for Linux and macOS. On Windows, type `.\secure_hands.exe` instead of `./secure_hands`.

## 3. Run the setup

Run it as the user that will run the server.

```bash
./secure_hands setup
```

Answer the questions. The value in `[ ]` is the default; press Enter to accept it.

| Question | Answer |
| --- | --- |
| Public URL | The public URL |
| Exposure | `proxy` behind a reverse proxy, or `direct` if the server faces the network directly |
| Listen address / Port | Where the server listens. The default address is `127.0.0.1` for `proxy` and `0.0.0.0` for `direct`; the default port is `9680` for both |
| Trusted proxies | The address of the reverse proxy (`proxy` only). Keep the default if the proxy is on the same server |
| TLS certificate / key | The certificate and private key files (`direct` only) |
| Site name | The name shown on the screens |
| Default language / time zone | The language and time zone of new users |
| Storage of new uploads | Where files are stored: `local` (this server) or `s3` (S3 compatible storage) |
| Server-side encryption policy | The policy for server-side encryption |
| End-to-end encryption policy | The policy for end-to-end encryption (asked only when the public URL is HTTPS) |
| Create the first administrator? | Whether to create the first administrator. Then give the email address (login ID), display name, password, language and time zone |

The encryption policies are `disabled` (not used), `optional_off` (can be chosen, off by default), `optional_on` (can be chosen, on by default) and `required` (always used).

### Setting up without questions

You can give every answer as an option. Pass the password in a file that has it on the first line, and delete the file afterwards.

Behind a reverse proxy:

```bash
./secure_hands setup --public-url https://files.example.org --exposure proxy \
  --admin-email admin@example.org --admin-password-file ./admin-password.txt
```

Facing the network directly:

```bash
./secure_hands setup --public-url https://files.example.org:8443 --exposure direct --port 8443 \
  --tls-cert ./fullchain.pem --tls-key ./privkey.pem \
  --admin-email admin@example.org --admin-password-file ./admin-password.txt
```

The [command reference](command-reference.md#setup) lists every option.

### Where the data is stored

To keep the data somewhere else, add the same `--data-dir <folder>` to `setup` and to every later command.

The setup creates `secret.key` in the data folder. **Back up this file right away, and keep the copy apart from your other data.** Without it, encrypted files and other encrypted data cannot be recovered.

## 4. Configure the reverse proxy

You need this only if you chose `proxy`. Configure the proxy as follows:

- Accept HTTPS and forward to `http://127.0.0.1:9680` (the listen address and port).
- Forward the path of the URL unchanged.
- Pass the `Host` header unchanged, and add the IP address of the client to the `X-Forwarded-For` header.
- Accept request bodies of up to 64 MiB.
- Wait for a response for longer than 130 seconds.
- Pass on the response of `<public URL>/api/v1/events` without buffering. The screens use it for live updates.

## 5. Start the server

```bash
./secure_hands service start
```

The server keeps running in this terminal. Run `./secure_hands service status` in another terminal to check it.

Open the public URL in a browser. The setup is complete when you can sign in with the login ID and password of the administrator.

To stop the server, press Ctrl+C in its terminal, or run `./secure_hands service stop` in another one.

### Keeping it running

You can also start the server from systemd, supervisor or a similar tool to keep it running. The command is `secure_hands service start`, which runs in the foreground. The server stops on SIGTERM after it finishes the work in progress, so allow at least 40 seconds for it to stop.

## 6. Changing the settings

Once the server is running, administrators can change the site name, size limits, email delivery and more under **Settings**.

To change the public URL, the listen address, the port or the certificate, stop the server, run `./secure_hands setup` again, and start it again.
