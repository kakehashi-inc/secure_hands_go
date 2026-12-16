package services

import (
	"context"
	"database/sql"
	"log/slog"
	"slices"
	"strconv"
	"sync"
	"time"

	"secure_hands/app/models"
)

// Kinds of the change notifications (the Event enum of
// Documents/openapi.json).
const (
	// EventFileChanged: a file was created, changed or removed.
	EventFileChanged = "file.changed"
	// EventRequestChanged: a file request link was created, changed or
	// removed, or received a file.
	EventRequestChanged = "request.changed"
	// EventUserChanged: a user was created, changed or deleted (to the
	// administrators).
	EventUserChanged = "user.changed"
	// EventGroupChanged: a group, its permissions or its members changed (to
	// the administrators and the members before and after the change).
	EventGroupChanged = "group.changed"
	// EventAPIKeyChanged: an API key was created, changed, revoked or
	// deleted (to its owner and the administrators).
	EventAPIKeyChanged = "api_key.changed"
	// EventMeChanged: the own account changed (to the user).
	EventMeChanged = "me.changed"
	// EventSettingsChanged: the settings or the logo changed (to everyone).
	EventSettingsChanged = "settings.changed"
	// EventSessionRevoked: the session of the stream ended; the stream
	// closes after it.
	EventSessionRevoked = "session.revoked"
	// EventResync: everything shown may have changed (to everyone).
	EventResync = "resync"
)

// EventKinds lists every kind of change notification.
var EventKinds = []string{
	EventFileChanged, EventRequestChanged, EventUserChanged, EventGroupChanged, EventAPIKeyChanged,
	EventMeChanged, EventSettingsChanged, EventSessionRevoked, EventResync,
}

// Limits of the event streams.
const (
	// MaxUserEventStreams caps the streams of one user
	// (concurrency_limited, kind events).
	MaxUserEventStreams = 10
	// MaxEventStreams caps the streams of the server (server_busy).
	MaxEventStreams = 1000
	// EventStreamBuffer is how many notifications a stream holds while its
	// connection is slow; a stream that would hold more is closed.
	EventStreamBuffer = 64
	// EventPingInterval is the interval of the keep-alive comment of a
	// stream, which also checks its session.
	EventPingInterval = 30 * time.Second
	// EventRetryMillis is the reconnection delay that a stream asks of the
	// browser.
	EventRetryMillis = 5000
	// eventsBusyRetryAfter is the Retry-After, in seconds, of a refused
	// stream when the server holds MaxEventStreams.
	eventsBusyRetryAfter = 5
	// eventConcurrencyKind is params.kind of concurrency_limited for the
	// streams.
	eventConcurrencyKind = "events"
)

// Event is a change notification. Only the kind and the id of the changed
// resource are sent; the screens read the resource again through the API,
// which applies the authorization.
type Event struct {
	Kind string
	// ID is the id of the changed resource (the user for me.changed); 0
	// for the kinds without one.
	ID int64
	// Users are users to notify besides those that the kind selects: the
	// members added or removed (group.changed) and the owner of the key
	// (api_key.changed).
	Users []int64
	// Sessions are the sessions whose streams session.revoked ends.
	Sessions []int64
	// Groups are the groups whose members file.changed reaches.
	Groups []int64
	// Shared makes file.changed reach the users with shared.view, and
	// Owned those with others.view.
	Shared, Owned bool
}

// Data returns the data of the message of e: {"id":<ID>}, or {} without an
// id.
func (e Event) Data() string {
	if e.ID == 0 {
		return "{}"
	}
	return `{"id":` + strconv.FormatInt(e.ID, 10) + `}`
}

// merge adds the users, the sessions, the groups and the reach of o, an
// event of the same kind and id, to e.
func (e *Event) merge(o Event) {
	for _, g := range o.Groups {
		if !slices.Contains(e.Groups, g) {
			e.Groups = append(e.Groups, g)
		}
	}
	e.Shared, e.Owned = e.Shared || o.Shared, e.Owned || o.Owned
	for _, u := range o.Users {
		if !slices.Contains(e.Users, u) {
			e.Users = append(e.Users, u)
		}
	}
	for _, s := range o.Sessions {
		if !slices.Contains(e.Sessions, s) {
			e.Sessions = append(e.Sessions, s)
		}
	}
}

// eventAccess is what the hub keeps of a connected user to choose the
// recipients of the notifications: the role, the effective permissions and
// the groups. It is never used for authorization.
type eventAccess struct {
	admin       bool
	permissions []string
	groups      []int64
}

// eventUser is a user with at least one stream.
type eventUser struct {
	access  eventAccess
	streams int
}

// Events delivers the change notifications to the event streams of the
// browser sessions (GET /api/v1/events). It keeps, for each connected user,
// the role, the effective permissions and the groups to choose the
// recipients, and reads them again from the database when a notification
// says they may have changed. Nothing runs and nothing is kept while no
// stream is open.
type Events struct {
	db      *sql.DB
	mu      sync.Mutex
	streams map[*EventStream]struct{}
	users   map[int64]*eventUser
	closed  bool
}

// NewEvents returns the notifications of the server over db.
func NewEvents(db *sql.DB) *Events {
	return &Events{db: db, streams: map[*EventStream]struct{}{}, users: map[int64]*eventUser{}}
}

// EventStream is one open event stream: the notifications for it arrive on
// C until Done is closed.
type EventStream struct {
	events    *Events
	userID    int64
	sessionID int64
	c         chan Event
	done      chan struct{}
	// ended and revoked are guarded by events.mu; revoked marks a stream
	// ended by session.revoked.
	ended   bool
	revoked bool
}

// C returns the notifications of the stream.
func (s *EventStream) C() <-chan Event {
	return s.c
}

// Done is closed when the stream ends: its session ended (Revoked), it fell
// EventStreamBuffer notifications behind, or the server stops.
func (s *EventStream) Done() <-chan struct{} {
	return s.done
}

// Revoked reports whether the stream ended because its session ended.
func (s *EventStream) Revoked() bool {
	s.events.mu.Lock()
	defer s.events.mu.Unlock()
	return s.revoked
}

// SessionID returns the id of the session of the stream.
func (s *EventStream) SessionID() int64 {
	return s.sessionID
}

// Close ends the stream when its connection closes; it may be called more
// than once.
func (s *EventStream) Close() {
	s.events.mu.Lock()
	defer s.events.mu.Unlock()
	s.events.end(s, false)
}

// Open opens a stream for the browser session of actor, whose access was
// read at its authentication. A user holding MaxUserEventStreams streams is
// concurrency_limited, and a server holding MaxEventStreams streams (or
// stopping) is server_busy.
func (e *Events) Open(actor *Actor) (*EventStream, error) {
	if actor.Session == nil {
		return nil, ErrSessionRequired
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	u := e.users[actor.User.ID]
	switch {
	case e.closed:
		return nil, ServerBusy(eventsBusyRetryAfter)
	case u != nil && u.streams >= MaxUserEventStreams:
		return nil, ConcurrencyLimited(MaxUserEventStreams, eventConcurrencyKind)
	case len(e.streams) >= MaxEventStreams:
		return nil, ServerBusy(eventsBusyRetryAfter)
	}
	if u == nil {
		u = &eventUser{}
		e.users[actor.User.ID] = u
	}
	u.streams++
	u.access = eventAccess{
		admin: actor.User.Role == models.RoleAdmin, permissions: slices.Clone(actor.Permissions),
		groups: slices.Clone(actor.GroupIDs),
	}
	s := &EventStream{
		events: e, userID: actor.User.ID, sessionID: actor.Session.ID,
		c: make(chan Event, EventStreamBuffer), done: make(chan struct{}),
	}
	e.streams[s] = struct{}{}
	return s, nil
}

// Close ends every stream and refuses new ones; the server calls it when it
// stops.
func (e *Events) Close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.closed = true
	for s := range e.streams {
		e.end(s, false)
	}
}

// end ends the stream s, as revoked when revoked is set. e.mu must be held.
func (e *Events) end(s *EventStream, revoked bool) {
	if s.ended {
		return
	}
	s.ended, s.revoked = true, revoked
	close(s.done)
	delete(e.streams, s)
	if u := e.users[s.userID]; u != nil {
		if u.streams--; u.streams <= 0 {
			delete(e.users, s.userID)
		}
	}
}

// Publish delivers events to their recipients. The access of the connected
// users that an event may have changed (the user of user.changed and
// me.changed, the members of group.changed before and after the change, and
// everyone for resync) is read again from the database first. A stream that
// cannot take a notification is closed; the browser connects again and
// reads everything. Publish never blocks on a stream.
func (e *Events) Publish(ctx context.Context, events ...Event) {
	if e == nil || len(events) == 0 {
		return
	}
	refresh, members := e.plan(events)
	loaded := e.load(context.WithoutCancel(ctx), refresh)
	e.mu.Lock()
	defer e.mu.Unlock()
	for id, access := range loaded {
		if u := e.users[id]; u != nil {
			u.access = access
		}
	}
	for _, ev := range events {
		e.deliver(ev, members[ev.ID])
	}
}

// plan returns the connected users whose access events may have changed,
// and, for each group of a group.changed, the connected users that belong to
// it before the change.
func (e *Events) plan(events []Event) (refresh []int64, members map[int64][]int64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.users) == 0 {
		return nil, nil
	}
	members = map[int64][]int64{}
	add := func(id int64) {
		if e.users[id] != nil && !slices.Contains(refresh, id) {
			refresh = append(refresh, id)
		}
	}
	for _, ev := range events {
		switch ev.Kind {
		case EventUserChanged, EventMeChanged:
			add(ev.ID)
		case EventGroupChanged:
			for id, u := range e.users {
				if slices.Contains(u.access.groups, ev.ID) {
					members[ev.ID] = append(members[ev.ID], id)
					add(id)
				}
			}
			for _, id := range ev.Users {
				add(id)
			}
		case EventResync:
			for id := range e.users {
				add(id)
			}
		}
	}
	return refresh, members
}

// load reads the access of the users with ids. A user that cannot be read
// keeps the access the hub has; a deleted user is skipped, as the end of
// its sessions ends its streams.
func (e *Events) load(ctx context.Context, ids []int64) map[int64]eventAccess {
	out := make(map[int64]eventAccess, len(ids))
	for _, id := range ids {
		user, err := models.GetUser(ctx, e.db, id)
		if err == nil && user.DeletedAt != nil {
			continue
		}
		a := &Actor{User: user}
		if err == nil {
			err = LoadAccess(ctx, e.db, a)
		}
		if err != nil {
			slog.Warn("failed to read the access of a user for the notifications", "user_id", id, "error", err)
			continue
		}
		out[id] = eventAccess{admin: user.Role == models.RoleAdmin, permissions: a.Permissions, groups: a.GroupIDs}
	}
	return out
}

// deliver sends ev to the streams that it selects; members are the
// connected users that belonged to the group of a group.changed before the
// change. e.mu must be held.
func (e *Events) deliver(ev Event, members []int64) {
	for s := range e.streams {
		u := e.users[s.userID]
		var to bool
		switch ev.Kind {
		case EventUserChanged:
			to = u.access.admin
		case EventMeChanged:
			to = s.userID == ev.ID
		case EventGroupChanged:
			to = u.access.admin || slices.Contains(members, s.userID) ||
				slices.Contains(u.access.groups, ev.ID) || slices.Contains(ev.Users, s.userID)
		case EventAPIKeyChanged:
			to = u.access.admin || slices.Contains(ev.Users, s.userID)
		case EventFileChanged, EventRequestChanged:
			to = u.access.admin || slices.Contains(ev.Users, s.userID) ||
				slices.ContainsFunc(ev.Groups, func(g int64) bool { return slices.Contains(u.access.groups, g) }) ||
				(ev.Shared && slices.Contains(u.access.permissions, models.PermissionSharedView)) ||
				(ev.Owned && slices.Contains(u.access.permissions, models.PermissionOthersView))
		case EventSettingsChanged, EventResync:
			to = true
		case EventSessionRevoked:
			if slices.Contains(ev.Sessions, s.sessionID) {
				e.end(s, true)
			}
		}
		if !to {
			continue
		}
		select {
		case s.c <- ev:
		default:
			e.end(s, false)
		}
	}
}

// Streams returns the number of open streams.
func (e *Events) Streams() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.streams)
}
