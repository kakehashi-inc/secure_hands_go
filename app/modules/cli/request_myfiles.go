package cli

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"secure_hands/app/modules"
	"secure_hands/app/modules/client"
	"secure_hands/app/modules/services"
)

// Actions of request my-files.
const (
	myFilesList     = "list"
	myFilesDownload = "download"
	myFilesEdit     = "edit"
	myFilesDelete   = "delete"
	myFilesRestore  = "restore"
)

// RequestMyFilesCmd lets the person who sent files to a link list,
// download, rename, comment on, delete and restore them while the link
// accepts files. It uses the public routes of the site with the uploader
// token that file upload --to-request kept, and shows the dates in the
// time zone of the OS.
type RequestMyFilesCmd struct {
	publicCommand
	Action              string  `arg:"" enum:"list,download,edit,delete,restore" placeholder:"list|download|edit|delete|restore" help:"What to do: list the files, or download, edit, delete or restore the file ID"`
	URL                 string  `arg:"" placeholder:"URL" help:"URL of the file request link"`
	ID                  *string `arg:"" optional:"" placeholder:"ID" help:"ID of the file (from the list), for every action but list"`
	UploaderTokenFile   string  `name:"uploader-token-file" required:"" placeholder:"PATH" help:"File that \"file upload --to-request\" wrote with --uploader-token-file"`
	RequestPasswordFile *string `name:"request-password-file" placeholder:"FILE|-" help:"File with the access password of the link on its first line (default: ask on the terminal)"`
	Output              *string `short:"o" placeholder:"PATH" help:"Where download writes the file: a path, or an existing directory (default: the name of the file in the current directory)"`
	Force               bool    `help:"Let download replace an existing file"`
	Name                *string `placeholder:"NAME" help:"New name of the file, with edit"`
	Comment             *string `placeholder:"TEXT" help:"New comment of the file, with edit (empty to remove it)"`
	CommentFile         *string `name:"comment-file" placeholder:"FILE|-" help:"File with the new comment of the file, with edit"`
	Yes                 bool    `short:"y" help:"Let delete go on without asking for confirmation"`
}

func (c *RequestMyFilesCmd) stdinArgs() []*string {
	return []*string{c.RequestPasswordFile, c.CommentFile}
}

// check rejects an ID with list, its absence with the other actions, and
// the arguments that belong to another action.
func (c *RequestMyFilesCmd) check() error {
	switch {
	case c.Action == myFilesList && c.ID != nil:
		return argumentErrorf("list takes no ID")
	case c.Action != myFilesList && c.ID == nil:
		return argumentErrorf("%s needs the ID of the file", c.Action)
	}
	for _, f := range []struct {
		given  bool
		name   string
		action string
	}{
		{c.Output != nil, "-o", myFilesDownload}, {c.Force, "--force", myFilesDownload},
		{c.Name != nil, "--name", myFilesEdit}, {c.Comment != nil, "--comment", myFilesEdit},
		{c.CommentFile != nil, "--comment-file", myFilesEdit}, {c.Yes, "-y", myFilesDelete},
	} {
		if f.given && f.action != c.Action {
			return argumentErrorf("%s can be used only with %s", f.name, f.action)
		}
	}
	return nil
}

// Run checks the arguments and runs the action.
func (c *RequestMyFilesCmd) Run(env *Env) error {
	if err := c.check(); err != nil {
		return err
	}
	ctx := context.Background()
	if c.Action == myFilesList {
		return c.list(ctx, env)
	}
	id, err := fileID(*c.ID)
	if err != nil {
		return err
	}
	switch c.Action {
	case myFilesDownload:
		return c.download(ctx, env, id)
	case myFilesEdit:
		return c.edit(ctx, env, id)
	case myFilesDelete:
		return c.delete(ctx, env, id)
	}
	return c.restore(ctx, env, id)
}

// open returns the link of the URL with the uploader token of the token
// file, unlocked when it has an access password. A missing token file, or
// one of another link, is an ExitError with ExitArgument; so is a link with
// end-to-end encryption unless anyE2E.
func (c *RequestMyFilesCmd) open(ctx context.Context, env *Env, anyE2E bool) (*publicLink, error) {
	link, err := openPublicLink(env, c.URL)
	if err != nil {
		return nil, err
	}
	token, found, err := readUploaderToken(c.UploaderTokenFile, link.server, link.token)
	switch {
	case err != nil:
		return nil, err
	case !found:
		return nil, argumentErrorf("the uploader token file %s does not exist: \"file upload --to-request\" writes it with --uploader-token-file",
			c.UploaderTokenFile)
	}
	link.uploader = token
	view, err := link.open(ctx, env, c.RequestPasswordFile)
	if err != nil {
		return nil, err
	}
	if view.E2E && !anyE2E {
		return nil, argumentErrorf("%s", e2eRequestMessage)
	}
	return link, nil
}

// myFilePath returns the path of the file id of the person on the link
// with suffix.
func myFilePath(link *publicLink, id int64, suffix string) string {
	return link.path("/my-files/" + strconv.FormatInt(id, 10) + suffix)
}

// listMyFiles returns every file of the person on the link, following the
// pages.
func listMyFiles(ctx context.Context, link *publicLink) ([]services.MyFile, error) {
	out := []services.MyFile{}
	q := url.Values{}
	for {
		var p services.MyFiles
		if _, err := link.do(ctx, client.Request{Method: http.MethodGet, Path: link.path("/my-files"), Query: q}, &p); err != nil {
			return nil, err
		}
		out = append(out, p.Items...)
		if p.NextCursor == nil {
			return out, nil
		}
		q.Set("cursor", *p.NextCursor)
	}
}

// findMyFile returns the file id of the person on the link; one that is
// not among them is an ExitError with ExitArgument (not_found).
func findMyFile(ctx context.Context, link *publicLink, id int64) (services.MyFile, error) {
	files, err := listMyFiles(ctx, link)
	if err != nil {
		return services.MyFile{}, err
	}
	for _, f := range files {
		if f.ID == id {
			return f, nil
		}
	}
	return services.MyFile{}, &modules.ExitError{Code: modules.ExitArgument, ErrorCode: services.CodeNotFound,
		Message: "file " + idText(id) + " is not among the files you sent to the link"}
}

// myFileName renders the name of a file, "(encrypted)" for an end-to-end
// encrypted one.
func myFileName(f services.MyFile) string {
	if f.Name == "" && f.E2EMeta != nil {
		return "(encrypted)"
	}
	return f.Name
}

// printMyFile prints a file after an action: text, the ID with -q and the
// file with --json.
func printMyFile(env *Env, f services.MyFile, text string) error {
	env.Text("%s", text)
	env.Quiet(idText(f.ID))
	return env.JSONAt(f, time.Local)
}

// list prints the files, those deleted within the grace period included:
// ID, NAME, SIZE, RECEIVED, COMMENT (cut like that of the received files)
// and STATUS ("deleted" during the grace period).
func (c *RequestMyFilesCmd) list(ctx context.Context, env *Env) error {
	link, err := c.open(ctx, env, true)
	if err != nil {
		return err
	}
	files, err := listMyFiles(ctx, link)
	if err != nil {
		return err
	}
	switch env.Mode {
	case modules.OutputQuiet:
		for _, f := range files {
			env.Quiet(idText(f.ID))
		}
		return nil
	case modules.OutputJSON:
		return env.JSONAt(services.MyFiles{Items: files}, time.Local)
	}
	rows := [][]string{{"ID", "NAME", "SIZE", "RECEIVED", "COMMENT", "STATUS"}}
	for _, f := range files {
		comment := services.File{Comment: &f.Comment, E2EComment: f.E2EComment}
		status := "-"
		if f.DeletedAt != nil {
			status = "deleted"
		}
		rows = append(rows, []string{idText(f.ID), myFileName(f), formatBytes(uint64(max(0, f.Size))),
			tableTime(&f.CreatedAt, time.Local), commentCell(comment), status})
	}
	env.Table(rows)
	return nil
}

// download downloads the file id like file download, resuming after a
// broken connection.
func (c *RequestMyFilesCmd) download(ctx context.Context, env *Env, id int64) error {
	link, err := c.open(ctx, env, false)
	if err != nil {
		return err
	}
	f, err := findMyFile(ctx, link, id)
	if err != nil {
		return err
	}
	return downloadTo(env, f.Name, c.Output, c.Force, func(ctx context.Context, offset int64, etag, _ string) (*fileContent, error) {
		req := client.Request{Method: http.MethodGet, Path: myFilePath(link, id, "/content"), Header: link.header(nil)}
		return openRange(ctx, link.client, req, offset, etag)
	})
}

// edit reads the file id to get its ETag, then sends the changes with it
// in If-Match: a file changed in between is refused (412, ExitExec).
func (c *RequestMyFilesCmd) edit(ctx context.Context, env *Env, id int64) error {
	comment, err := commentArg(env, c.Comment, c.CommentFile)
	if err != nil {
		return err
	}
	if c.Name == nil && !comment.Present() {
		return argumentErrorf("give at least one change: --name, --comment or --comment-file")
	}
	link, err := c.open(ctx, env, false)
	if err != nil {
		return err
	}
	f, err := findMyFile(ctx, link, id)
	if err != nil {
		return err
	}
	in := services.MyFileUpdate{Comment: comment}
	setOptional(&in.Name, c.Name)
	var out services.MyFile
	req := client.Request{Method: http.MethodPatch, Path: myFilePath(link, id, ""), Body: &in, IfMatch: f.ETag}
	if _, err := link.do(ctx, req, &out); err != nil {
		return err
	}
	return printMyFile(env, out, "Changed file "+idText(out.ID)+".")
}

// delete deletes the file id after the confirmation; restore brings it
// back during the grace period.
func (c *RequestMyFilesCmd) delete(ctx context.Context, env *Env, id int64) error {
	if err := env.confirm(c.Yes, "Delete the file "+idText(id)+" that you sent?"); err != nil {
		return err
	}
	link, err := c.open(ctx, env, true)
	if err != nil {
		return err
	}
	if _, err := link.do(ctx, client.Request{Method: http.MethodDelete, Path: myFilePath(link, id, "")}, nil); err != nil {
		return err
	}
	env.Text("Deleted file %d; \"request my-files restore\" brings it back within %d seconds.", id, services.FileDeleteGrace)
	env.Quiet(idText(id))
	return env.JSON(map[string]int64{"deleted": id})
}

// restore restores the file id that the person deleted.
func (c *RequestMyFilesCmd) restore(ctx context.Context, env *Env, id int64) error {
	link, err := c.open(ctx, env, true)
	if err != nil {
		return err
	}
	var out services.MyFile
	if _, err := link.do(ctx, client.Request{Method: http.MethodPost, Path: myFilePath(link, id, "/restore")}, &out); err != nil {
		return err
	}
	return printMyFile(env, out, "Restored file "+idText(out.ID)+".")
}
