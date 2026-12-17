# SecureHands

[日本語](README-ja.md)

## 1. System overview

SecureHands is a server for exchanging files safely: files that are too large for email, or that nobody else should see. You run it on your own machine, so your files never have to be handed to an outside service.

The people you exchange files with need only a browser. They do not need an account or an app.

### What you can do

**Send files**

- Upload by drag and drop, then give the other person a link or a QR code.
- Protect a link with an expiration date, a download limit and a password.
- Create links to images and videos that you can embed directly in a web page.

**Receive files**

- Create a file request link and share it. Anyone with the link can send you files from that page.
- Decide how long it stays open, how many files it accepts and how large they may be.

**Keep files safe**

- Files are stored encrypted.
- With end-to-end encryption, files are encrypted in the sender's browser and not even the server can read them.
- Protect sign-in with two-factor authentication using an authenticator app.

**Work as a team**

- Create users and groups, and share files and file request links with a group or with everyone.
- See who did what, and when, in the logs.
- Use the web interface in 15 languages, with a light or a dark theme (languages other than English and Japanese are machine translated).

### Requirements

| Who | What you need |
| --- | --- |
| People who send or receive files | The latest version of Chrome, Edge, Firefox or Safari, or the one before it (phones and tablets included) |
| The person who runs the server | Linux, macOS 13 or later, or Windows 10 (1903) or later, on Intel/AMD (amd64) or ARM (arm64) |

You do not need to install a database or any other software.

### Getting started

These steps let you try SecureHands on your own computer.

1. Download the zip for your operating system from the [releases page](https://github.com/kakehashi-inc/secure_hands_go/releases) and extract it.
2. Open a terminal in the extracted folder and run the setup.

   ```bash
   ./secure_hands setup
   ```

   Answer these questions as shown. For every other question, just press Enter.

   | Question | Answer |
   | --- | --- |
   | Public URL | `http://localhost:8080` |
   | Exposure | `proxy` (the site can then be opened only from this computer) |
   | Administrator login ID | Your email address |
   | Administrator password | A password of your choice (asked twice) |

3. Start the server.

   ```bash
   ./secure_hands service start
   ```

4. Open http://localhost:8080 in your browser and sign in with the login ID and password you chose.

To stop the server, press Ctrl+C in the terminal where it runs. On Windows, type `.\secure_hands.exe` instead of `./secure_hands`.

### Using SecureHands

- **Send a file**: drag it onto the **Files** screen, choose the expiration and the download limit, and upload it. Then share the link you get.
- **Receive files**: create a link under **File requests** and share it. The files you receive appear under **Received** on the **Files** screen.
- **Add people**: administrators add them under **Users** and **Groups**.
- **Change the site**: administrators can change the site name, logo, size limits, email delivery and more under **Settings**.

You can do the same from the command line. Run `./secure_hands --help` for the list of commands.

### Before you open the site to others

- **Use HTTPS.** Over plain HTTP, passwords and files travel unencrypted. End-to-end encryption also works only over HTTPS.
- **Back up `secret.key`.** This key file is in the `data` folder next to the executable. If you lose it, your stored files cannot be recovered. Keep the copy apart from your other data.
- **Tell your users that IP addresses are recorded.** SecureHands records the IP addresses of visitors so that you can investigate misuse. You can change how they are recorded, and for how long, under **Settings**.

### Documentation

- [Setup guide](Documents/setup-guide.md)
- [Command reference](Documents/command-reference.md)
- [API reference](Documents/api-reference.md)

### License

SecureHands is released under the [Apache License 2.0](LICENSE). The licenses of the bundled software are in [THIRD_PARTY_LICENSES.txt](THIRD_PARTY_LICENSES.txt).

## 2. Developer reference

### Generating the icons

```bash
convert frontend/public/icons/app-icon-org.png -define icon:auto-resize=256,128,96,64,48,32,24,16 frontend/public/favicon.ico

convert frontend/public/icons/app-icon-org.png -resize 72x72   frontend/public/icons/icon-72x72.png
convert frontend/public/icons/app-icon-org.png -resize 96x96   frontend/public/icons/icon-96x96.png
convert frontend/public/icons/app-icon-org.png -resize 128x128 frontend/public/icons/icon-128x128.png
convert frontend/public/icons/app-icon-org.png -resize 144x144 frontend/public/icons/icon-144x144.png
convert frontend/public/icons/app-icon-org.png -resize 152x152 frontend/public/icons/icon-152x152.png
convert frontend/public/icons/app-icon-org.png -resize 192x192 frontend/public/icons/icon-192x192.png
convert frontend/public/icons/app-icon-org.png -resize 384x384 frontend/public/icons/icon-384x384.png
convert frontend/public/icons/app-icon-org.png -resize 512x512 frontend/public/icons/icon-512x512.png
convert frontend/public/icons/app-icon-org.png -resize 180x180 frontend/public/icons/apple-touch-icon.png
```

### Go commands

Add or update the debug module

```bash
go install github.com/go-delve/delve/cmd/dlv@latest
```

Add a module

```bash
go get <package-name>
```

Add and build a module

```bash
go install <package-name>
```

Create the module file

```bash
go mod init <module-name>
```

Download a module (all modules of go.mod when the name is omitted)

```bash
go mod download <module-name>
```

Tidy the modules (make the sources and go.mod match)

```bash
go mod tidy
```

Update the modules

```bash
go get -u
```

Update the Go version

```bash
go mod tidy --go=1.27.4
```

Clear the caches

```bash
go clean --cache --testcache
```

### Frontend commands

Install the dependencies

```bash
cd frontend
yarn install
```

Build (writes to `frontend/dist`; required before `go build` and `go vet`, because `go:embed` reads it)

```bash
cd frontend
yarn build
```

Type check

```bash
cd frontend
yarn lint
```

Format (below `src`)

```bash
cd frontend
yarn format
```

Place the Material Icons fonts (copies them from `node_modules` to `src/assets/fonts`)

```bash
cd frontend
yarn setup:fonts
```

### Starting

```bash
go run . --data-dir ./data service start
```

The web interface opens at http://localhost:8080. The runtime data (such as the database file) is created in the directory of `--data-dir`.

### Lint and tests

```bash
make lint
make test
```

### Building and releasing

Build (requires `cd frontend && yarn build` first)

```bash
go build
```

Release

```bash
make
```
