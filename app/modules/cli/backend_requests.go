package cli

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"secure_hands/app/modules/client"
	"secure_hands/app/modules/services"
)

// requestBackend is the part of a Backend that works on the file request
// links and their received files.
type requestBackend interface {
	ListFileRequests(ctx context.Context, query url.Values) (services.FileRequestPage, error)
	GetFileRequest(ctx context.Context, id int64) (services.FileRequest, error)
	CreateFileRequest(ctx context.Context, in services.FileRequestCreate) (services.FileRequest, error)
	UpdateFileRequest(ctx context.Context, id int64, in services.FileRequestUpdate) (services.FileRequest, error)
	DeleteFileRequest(ctx context.Context, id int64, in services.FileRequestDelete) error
	RestoreFileRequest(ctx context.Context, id int64) (services.FileRequest, error)
	RegenerateFileRequestLink(ctx context.Context, id int64) (services.FileRequest, error)
	MoveFileRequestToShared(ctx context.Context, id int64, in services.MoveToShared) (services.FileRequest, error)
	TransferFileRequest(ctx context.Context, id int64, in services.FileRequestTransfer) (services.FileRequest, error)
	ListFileRequestMembers(ctx context.Context, id int64) (services.FileRequestMembers, error)
	// ListFileRequestKeyRecipients returns the recipients of the key of the
	// link with id with their end-to-end state.
	ListFileRequestKeyRecipients(ctx context.Context, id int64) (services.KeyRecipientList, error)
	AddFileRequestMember(ctx context.Context, id int64, in services.FileRequestMemberAdd) (services.MemberUser, error)
	RemoveFileRequestMember(ctx context.Context, id, userID int64) error
	PutFileRequestMemberGroup(ctx context.Context, id, groupID int64) error
	RemoveFileRequestMemberGroup(ctx context.Context, id, groupID int64) error
	ListReceivedFiles(ctx context.Context, query url.Values) (services.FilePage, error)
	ListFileRequestFiles(ctx context.Context, id int64, query url.Values) (services.FilePage, error)
	// ZipFileRequest writes to w the ZIP archive of the received files ids
	// of the link with id (all of them when ids is empty) and returns the
	// number of files it holds.
	ZipFileRequest(ctx context.Context, id int64, ids []int64, w io.Writer) (int64, error)
}

func (b *LocalBackend) ListFileRequests(ctx context.Context, query url.Values) (services.FileRequestPage, error) {
	return withFiles(b, func(f *services.Files) (services.FileRequestPage, error) {
		return f.ListFileRequests(ctx, b.actor, query)
	})
}

func (b *LocalBackend) GetFileRequest(ctx context.Context, id int64) (services.FileRequest, error) {
	return withFiles(b, func(f *services.Files) (services.FileRequest, error) { return f.GetFileRequest(ctx, b.actor, id) })
}

func (b *LocalBackend) CreateFileRequest(ctx context.Context, in services.FileRequestCreate) (services.FileRequest, error) {
	return changeFiles(b, func(f *services.Files) (services.FileRequest, error) { return f.CreateFileRequest(ctx, b.actor, in) })
}

func (b *LocalBackend) UpdateFileRequest(ctx context.Context, id int64, in services.FileRequestUpdate) (services.FileRequest, error) {
	return changeFiles(b, func(f *services.Files) (services.FileRequest, error) {
		return f.UpdateFileRequest(ctx, b.actor, id, in, "")
	})
}

func (b *LocalBackend) DeleteFileRequest(ctx context.Context, id int64, in services.FileRequestDelete) error {
	_, err := changeFiles(b, func(f *services.Files) (struct{}, error) {
		return struct{}{}, f.DeleteFileRequest(ctx, b.actor, id, in, "")
	})
	return err
}

func (b *LocalBackend) RestoreFileRequest(ctx context.Context, id int64) (services.FileRequest, error) {
	return changeFiles(b, func(f *services.Files) (services.FileRequest, error) { return f.RestoreFileRequest(ctx, b.actor, id) })
}

func (b *LocalBackend) RegenerateFileRequestLink(ctx context.Context, id int64) (services.FileRequest, error) {
	return changeFiles(b, func(f *services.Files) (services.FileRequest, error) {
		return f.RegenerateFileRequestLink(ctx, b.actor, id)
	})
}

func (b *LocalBackend) MoveFileRequestToShared(ctx context.Context, id int64, in services.MoveToShared) (services.FileRequest, error) {
	return changeFiles(b, func(f *services.Files) (services.FileRequest, error) {
		return f.MoveFileRequestToShared(ctx, b.actor, id, in)
	})
}

func (b *LocalBackend) TransferFileRequest(ctx context.Context, id int64, in services.FileRequestTransfer) (services.FileRequest, error) {
	return changeFiles(b, func(f *services.Files) (services.FileRequest, error) {
		return f.TransferFileRequest(ctx, b.actor, id, in)
	})
}

func (b *LocalBackend) ListFileRequestMembers(ctx context.Context, id int64) (services.FileRequestMembers, error) {
	return withFiles(b, func(f *services.Files) (services.FileRequestMembers, error) {
		return f.ListFileRequestMembers(ctx, b.actor, id)
	})
}

func (b *LocalBackend) ListFileRequestKeyRecipients(ctx context.Context, id int64) (services.KeyRecipientList, error) {
	return withFiles(b, func(f *services.Files) (services.KeyRecipientList, error) {
		return f.ListFileRequestKeyRecipients(ctx, b.actor, id)
	})
}

func (b *LocalBackend) AddFileRequestMember(ctx context.Context, id int64, in services.FileRequestMemberAdd) (services.MemberUser, error) {
	return changeFiles(b, func(f *services.Files) (services.MemberUser, error) {
		return f.AddFileRequestMember(ctx, b.actor, id, in)
	})
}

func (b *LocalBackend) RemoveFileRequestMember(ctx context.Context, id, userID int64) error {
	_, err := changeFiles(b, func(f *services.Files) (struct{}, error) {
		return struct{}{}, f.RemoveFileRequestMember(ctx, b.actor, id, userID)
	})
	return err
}

func (b *LocalBackend) PutFileRequestMemberGroup(ctx context.Context, id, groupID int64) error {
	_, err := changeFiles(b, func(f *services.Files) (struct{}, error) {
		return struct{}{}, f.PutFileRequestMemberGroup(ctx, b.actor, id, groupID)
	})
	return err
}

func (b *LocalBackend) RemoveFileRequestMemberGroup(ctx context.Context, id, groupID int64) error {
	_, err := changeFiles(b, func(f *services.Files) (struct{}, error) {
		return struct{}{}, f.RemoveFileRequestMemberGroup(ctx, b.actor, id, groupID)
	})
	return err
}

func (b *LocalBackend) ListReceivedFiles(ctx context.Context, query url.Values) (services.FilePage, error) {
	return withFiles(b, func(f *services.Files) (services.FilePage, error) { return f.ListReceivedFiles(ctx, b.actor, query) })
}

func (b *LocalBackend) ListFileRequestFiles(ctx context.Context, id int64, query url.Values) (services.FilePage, error) {
	return withFiles(b, func(f *services.Files) (services.FilePage, error) {
		return f.ListFileRequestFiles(ctx, b.actor, id, query)
	})
}

// ZipFileRequest lists the received files of the link with id, checks that
// ids are among them (not_found names those that are not), and writes the
// archive of them through the operation of the local mode, which needs no
// ticket.
func (b *LocalBackend) ZipFileRequest(ctx context.Context, id int64, ids []int64, w io.Writer) (int64, error) {
	var linked []int64
	q := url.Values{"limit": {strconv.Itoa(services.MaxPageLimit)}}
	for {
		p, err := b.ListFileRequestFiles(ctx, id, q)
		if err != nil {
			return 0, err
		}
		for _, f := range p.Items {
			linked = append(linked, f.ID)
		}
		if p.NextCursor == nil || (len(ids) == 0 && len(linked) > services.MaxBulkFiles) {
			break
		}
		q.Set("cursor", *p.NextCursor)
	}
	if len(ids) == 0 {
		ids = linked
	}
	var outside []int64
	for _, fid := range ids {
		if !slices.Contains(linked, fid) {
			outside = append(outside, fid)
		}
	}
	if len(outside) > 0 {
		return 0, &services.Error{Code: services.CodeNotFound, Message: "files of the archive were not found",
			Params: map[string]any{"file_ids": outside}}
	}
	return b.ZipFiles(ctx, ids, w)
}

// requestCall sends a request on the link with id that answers a link.
func (b *RemoteBackend) requestCall(ctx context.Context, method string, id int64, suffix string, body any) (services.FileRequest, error) {
	var r services.FileRequest
	_, err := b.do(ctx, client.Request{Method: method, Path: idPath("/file-requests", id, suffix), Body: body}, &r)
	return r, err
}

func (b *RemoteBackend) ListFileRequests(ctx context.Context, query url.Values) (services.FileRequestPage, error) {
	var page services.FileRequestPage
	err := b.get(ctx, "/file-requests", query, &page)
	return page, err
}

func (b *RemoteBackend) GetFileRequest(ctx context.Context, id int64) (services.FileRequest, error) {
	var r services.FileRequest
	err := b.get(ctx, idPath("/file-requests", id, ""), nil, &r)
	return r, err
}

func (b *RemoteBackend) CreateFileRequest(ctx context.Context, in services.FileRequestCreate) (services.FileRequest, error) {
	var r services.FileRequest
	_, err := b.do(ctx, client.Request{Method: http.MethodPost, Path: "/file-requests", Body: &in}, &r)
	return r, err
}

func (b *RemoteBackend) UpdateFileRequest(ctx context.Context, id int64, in services.FileRequestUpdate) (services.FileRequest, error) {
	return b.requestCall(ctx, http.MethodPatch, id, "", &in)
}

func (b *RemoteBackend) DeleteFileRequest(ctx context.Context, id int64, in services.FileRequestDelete) error {
	q := url.Values{}
	if in.Received != "" {
		q.Set("received", in.Received)
	}
	if in.AcceptE2ELoss {
		q.Set("accept_e2e_loss", "true")
	}
	_, err := b.do(ctx, client.Request{Method: http.MethodDelete, Path: idPath("/file-requests", id, ""), Query: q}, nil)
	return err
}

func (b *RemoteBackend) RestoreFileRequest(ctx context.Context, id int64) (services.FileRequest, error) {
	return b.requestCall(ctx, http.MethodPost, id, "/restore", nil)
}

func (b *RemoteBackend) RegenerateFileRequestLink(ctx context.Context, id int64) (services.FileRequest, error) {
	return b.requestCall(ctx, http.MethodPost, id, "/regenerate-link", nil)
}

func (b *RemoteBackend) MoveFileRequestToShared(ctx context.Context, id int64, in services.MoveToShared) (services.FileRequest, error) {
	return b.requestCall(ctx, http.MethodPost, id, "/move-to-shared", &in)
}

func (b *RemoteBackend) TransferFileRequest(ctx context.Context, id int64, in services.FileRequestTransfer) (services.FileRequest, error) {
	return b.requestCall(ctx, http.MethodPost, id, "/transfer", &in)
}

func (b *RemoteBackend) ListFileRequestMembers(ctx context.Context, id int64) (services.FileRequestMembers, error) {
	var out services.FileRequestMembers
	err := b.get(ctx, idPath("/file-requests", id, "/members"), nil, &out)
	return out, err
}

func (b *RemoteBackend) AddFileRequestMember(ctx context.Context, id int64, in services.FileRequestMemberAdd) (services.MemberUser, error) {
	var m services.MemberUser
	_, err := b.do(ctx, client.Request{Method: http.MethodPost, Path: idPath("/file-requests", id, "/members"), Body: &in}, &m)
	return m, err
}

// memberCall sends method on the member path kind ("members" or
// "member-groups") of memberID of the link with id.
func (b *RemoteBackend) memberCall(ctx context.Context, method string, id int64, kind string, memberID int64) error {
	_, err := b.do(ctx, client.Request{Method: method,
		Path: idPath("/file-requests", id, "/"+kind+"/"+strconv.FormatInt(memberID, 10))}, nil)
	return err
}

func (b *RemoteBackend) RemoveFileRequestMember(ctx context.Context, id, userID int64) error {
	return b.memberCall(ctx, http.MethodDelete, id, "members", userID)
}

func (b *RemoteBackend) PutFileRequestMemberGroup(ctx context.Context, id, groupID int64) error {
	return b.memberCall(ctx, http.MethodPut, id, "member-groups", groupID)
}

func (b *RemoteBackend) RemoveFileRequestMemberGroup(ctx context.Context, id, groupID int64) error {
	return b.memberCall(ctx, http.MethodDelete, id, "member-groups", groupID)
}

func (b *RemoteBackend) ListReceivedFiles(ctx context.Context, query url.Values) (services.FilePage, error) {
	var page services.FilePage
	err := b.get(ctx, "/received-files", query, &page)
	return page, err
}

func (b *RemoteBackend) ListFileRequestFiles(ctx context.Context, id int64, query url.Values) (services.FilePage, error) {
	var page services.FilePage
	err := b.get(ctx, idPath("/file-requests", id, "/files"), query, &page)
	return page, err
}

// ZipFileRequest asks for the ticket of the archive (POST
// /file-requests/{id}/archive, without file_ids for all the received
// files), then copies the archive of the ticket to w.
func (b *RemoteBackend) ZipFileRequest(ctx context.Context, id int64, ids []int64, w io.Writer) (int64, error) {
	var in services.ArchiveRequest
	if len(ids) > 0 {
		in.FileIDs = services.Value(ids)
	}
	var ticket services.ArchiveTicket
	if _, err := b.do(ctx, client.Request{Method: http.MethodPost, Path: idPath("/file-requests", id, "/archive"), Body: &in},
		&ticket); err != nil {
		return 0, err
	}
	return ticket.Files, b.copyArchive(ctx, ticket, w)
}
