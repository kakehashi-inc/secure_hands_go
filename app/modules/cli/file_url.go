package cli

import (
	"context"
	"fmt"
	"strings"

	"rsc.io/qr"

	"secure_hands/app/modules"
	"secure_hands/app/modules/services"
)

// qrQuietZone is the white margin around a QR code, in modules.
const qrQuietZone = 4

// qrModulePixels is the size of one module in the width and the height of
// the SVG image.
const qrModulePixels = 8

// FileURLCmd prints the links of files.
type FileURLCmd struct {
	IDs    []string       `arg:"" name:"id" placeholder:"ID" help:"IDs of the files; the links are printed in this order"`
	Kind   string         `default:"page" enum:"page,direct,hotlink" placeholder:"page|direct|hotlink" help:"Which link: the download page (default), the direct download or the hotlink"`
	URLOut *string        `name:"url-out" placeholder:"PATH" help:"Write the links to this file, readable by its owner only, instead of the standard output"`
	QR     bool           `name:"qr" help:"Also write the QR code of the link as SVG to -o (one ID only)"`
	Output *string        `short:"o" placeholder:"FILE.svg" help:"File of the QR code (with --qr)"`
	Unlock E2EUnlockFlags `embed:""`
}

func (c *FileURLCmd) stdinArgs() []*string {
	return c.Unlock.files()
}

// fileLink is one link of the --json output.
type fileLink struct {
	ID  int64  `json:"id"`
	URL string `json:"url"`
}

// linkOf returns the link of kind of f. A file without that link fails.
// The link of an end-to-end encrypted file is its download page with the
// file key that keys opens (nil keys: the local mode, which fails).
func linkOf(ctx context.Context, f services.File, kind string, keys *e2eKeys) (string, error) {
	if f.E2E {
		switch {
		case keys == nil:
			return "", argumentErrorf("%s", e2eRemoteMessage)
		case kind != "page":
			return "", argumentErrorf("an end-to-end encrypted file has only its download page with its key as link")
		case f.ShareURL == nil:
			return "", argumentErrorf("the file has no download link")
		}
		key, err := keys.fileKey(ctx, f)
		if err != nil {
			return "", err
		}
		return keyLink(*f.ShareURL, key), nil
	}
	var link *string
	switch kind {
	case "direct":
		link = f.DirectURL
	case "hotlink":
		if f.HotlinkURL == nil {
			return "", argumentErrorf("the file has no hotlink: create it with \"file hotlink create\"")
		}
		link = f.HotlinkURL
	default:
		link = f.ShareURL
	}
	if link == nil {
		return "", argumentErrorf("the file has no download link")
	}
	return *link, nil
}

// Run prints the link of each file, one per line in the order of the IDs,
// or writes them to --url-out; with --qr it also writes the QR code of the
// one link.
func (c *FileURLCmd) Run(env *Env) error {
	ctx := context.Background()
	ids, err := fileIDs(c.IDs)
	if err != nil {
		return err
	}
	switch {
	case c.QR && c.Output == nil:
		return argumentErrorf("--qr needs -o FILE.svg")
	case !c.QR && c.Output != nil:
		return argumentErrorf("-o is the file of --qr")
	case c.QR && len(ids) != 1:
		return argumentErrorf("--qr takes exactly one ID")
	}
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	var keys *e2eKeys
	if rb, ok := b.(*RemoteBackend); ok {
		keys = newE2EKeys(env, rb, &c.Unlock)
	}
	results := &itemResults{env: env}
	links := []fileLink{}
	for _, id := range ids {
		f, err := b.GetFile(ctx, id)
		if err == nil {
			var link string
			if link, err = linkOf(ctx, f, c.Kind, keys); err == nil {
				results.succeeded()
				links = append(links, fileLink{ID: id, URL: link})
				continue
			}
		}
		results.fail("file "+idText(id), err)
	}
	if c.QR && len(links) == 1 {
		svg, err := qrSVG(links[0].URL)
		if err != nil {
			return err
		}
		if err := writePrivateFile(*c.Output, svg); err != nil {
			return err
		}
	}
	if err := c.print(env, links); err != nil {
		return err
	}
	return results.err()
}

// print writes links to --url-out or prints them.
func (c *FileURLCmd) print(env *Env, links []fileLink) error {
	if c.URLOut != nil {
		var b strings.Builder
		for _, l := range links {
			b.WriteString(l.URL + "\n")
		}
		if err := writePrivateFile(*c.URLOut, []byte(b.String())); err != nil {
			return err
		}
		env.Text("Wrote %d link(s) to %s", len(links), *c.URLOut)
		env.Quiet(*c.URLOut)
		return env.JSON(map[string]any{"count": len(links), "path": *c.URLOut})
	}
	for _, l := range links {
		env.Text("%s", l.URL)
		env.Quiet(l.URL)
	}
	return env.JSON(links)
}

// qrSVG returns the QR code of text with the error correction M as an SVG
// image: black modules on white, with a margin of qrQuietZone modules.
func qrSVG(text string) ([]byte, error) {
	code, err := qr.Encode(text, qr.M)
	if err != nil {
		return nil, modules.NewExitErrorf(modules.ExitArgument, "cannot make the QR code: %v", err)
	}
	n := code.Size + 2*qrQuietZone
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d" shape-rendering="crispEdges">`,
		n*qrModulePixels, n*qrModulePixels, n, n)
	fmt.Fprintf(&b, `<rect width="%d" height="%d" fill="#ffffff"/><path fill="#000000" d="`, n, n)
	for y := range code.Size {
		for x := 0; x < code.Size; {
			if !code.Black(x, y) {
				x++
				continue
			}
			run := 1
			for code.Black(x+run, y) {
				run++
			}
			fmt.Fprintf(&b, "M%d %dh%dv1h-%dz", x+qrQuietZone, y+qrQuietZone, run, run)
			x += run
		}
	}
	b.WriteString("\"/></svg>\n")
	return []byte(b.String()), nil
}
