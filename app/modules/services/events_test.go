package services

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"secure_hands/app/models"
)

// received returns the kinds of the notifications waiting on s.
func received(s *EventStream) []string {
	var kinds []string
	for {
		select {
		case ev := <-s.C():
			kinds = append(kinds, ev.Kind)
		default:
			return kinds
		}
	}
}

// ended reports whether s has ended.
func ended(s *EventStream) bool {
	select {
	case <-s.Done():
		return true
	default:
		return false
	}
}

func TestEventData(t *testing.T) {
	if got := (Event{Kind: EventUserChanged, ID: 42}).Data(); got != `{"id":42}` {
		t.Errorf("with an id: %s", got)
	}
	if got := (Event{Kind: EventResync}).Data(); got != `{}` {
		t.Errorf("without an id: %s", got)
	}
	var e *Events
	e.Publish(context.Background(), Event{Kind: EventResync})
}

func TestEventsOpenLimits(t *testing.T) {
	e := NewEvents(nil)
	sess := &models.Session{ID: 1}
	if _, err := e.Open(&Actor{User: models.User{ID: 1}, APIKey: &models.APIKey{ID: 1}}); !errors.Is(err, ErrSessionRequired) {
		t.Errorf("an API key = %v", err)
	}
	var first []*EventStream
	for range MaxUserEventStreams {
		s, err := e.Open(&Actor{User: models.User{ID: 1}, Session: sess})
		if err != nil {
			t.Fatal(err)
		}
		first = append(first, s)
	}
	_, err := e.Open(&Actor{User: models.User{ID: 1}, Session: sess})
	var se *Error
	if !errors.As(err, &se) || se.Code != CodeConcurrencyLimited || se.Params["kind"] != "events" ||
		se.Params["limit"] != MaxUserEventStreams || se.RetryAfter != 0 {
		t.Fatalf("one stream too many for a user = %v", err)
	}
	first[0].Close()
	first[0].Close()
	if _, err := e.Open(&Actor{User: models.User{ID: 1}, Session: sess}); err != nil {
		t.Errorf("after a stream closed = %v", err)
	}
	for id := int64(2); e.Streams() < MaxEventStreams; id++ {
		for range min(MaxUserEventStreams, MaxEventStreams-e.Streams()) {
			if _, err := e.Open(&Actor{User: models.User{ID: id}, Session: sess}); err != nil {
				t.Fatal(err)
			}
		}
	}
	_, err = e.Open(&Actor{User: models.User{ID: 9999}, Session: sess})
	if !errors.As(err, &se) || se.Code != CodeServerBusy || se.RetryAfter != 5 {
		t.Errorf("one stream too many for the server = %v", err)
	}

	e.Close()
	if !ended(first[1]) || first[1].Revoked() || e.Streams() != 0 {
		t.Errorf("after Close: ended %v, revoked %v, %d streams", ended(first[1]), first[1].Revoked(), e.Streams())
	}
	if _, err := e.Open(&Actor{User: models.User{ID: 1}, Session: sess}); !errors.As(err, &se) || se.Code != CodeServerBusy {
		t.Errorf("after Close = %v", err)
	}
}

func TestEventsRecipients(t *testing.T) {
	ctx := context.Background()
	f := newGroupFixture(t)
	ann := f.addUser(t, "ann@example.test", models.RoleUser)
	bob := f.addUser(t, "bob@example.test", models.RoleUser)
	group := f.newGroup(t, "Editors", nil, ann.ID)
	e := NewEvents(f.db)
	f.audit.Events = e
	open := func(user models.User) (*Actor, *EventStream) {
		actor := f.session(t, user)
		s, err := e.Open(actor)
		if err != nil {
			t.Fatal(err)
		}
		return actor, s
	}
	_, admin := open(f.admin)
	annActor, annStream := open(ann)
	_, bobStream := open(bob)
	check := func(step string, want map[*EventStream][]string) {
		t.Helper()
		for name, s := range map[string]*EventStream{"admin": admin, "ann": annStream, "bob": bobStream} {
			if got := received(s); !reflect.DeepEqual(got, want[s]) {
				t.Errorf("%s: %s received %v, want %v", step, name, got, want[s])
			}
		}
	}

	e.Publish(ctx, Event{Kind: EventUserChanged, ID: bob.ID})
	check("user.changed", map[*EventStream][]string{admin: {EventUserChanged}})
	e.Publish(ctx, Event{Kind: EventMeChanged, ID: ann.ID})
	check("me.changed", map[*EventStream][]string{annStream: {EventMeChanged}})
	e.Publish(ctx, Event{Kind: EventAPIKeyChanged, ID: 7, Users: []int64{bob.ID}})
	check("api_key.changed", map[*EventStream][]string{admin: {EventAPIKeyChanged}, bobStream: {EventAPIKeyChanged}})
	e.Publish(ctx, Event{Kind: EventSettingsChanged}, Event{Kind: EventResync})
	all := []string{EventSettingsChanged, EventResync}
	check("settings.changed and resync", map[*EventStream][]string{admin: all, annStream: all, bobStream: all})

	// A group change goes to the members before and after it.
	e.Publish(ctx, Event{Kind: EventGroupChanged, ID: group.ID})
	check("group.changed", map[*EventStream][]string{admin: {EventGroupChanged}, annStream: {EventGroupChanged}})
	if err := models.DeleteGroupMember(ctx, f.db, group.ID, ann.ID); err != nil {
		t.Fatal(err)
	}
	if err := models.InsertGroupMember(ctx, f.db, models.GroupMember{GroupID: group.ID, UserID: bob.ID, AddedAt: 1}); err != nil {
		t.Fatal(err)
	}
	e.Publish(ctx, Event{Kind: EventGroupChanged, ID: group.ID, Users: []int64{ann.ID, bob.ID}})
	both := map[*EventStream][]string{admin: {EventGroupChanged}, annStream: {EventGroupChanged}, bobStream: {EventGroupChanged}}
	check("group.changed of the members", both)
	e.Publish(ctx, Event{Kind: EventGroupChanged, ID: group.ID})
	check("group.changed after it", map[*EventStream][]string{admin: {EventGroupChanged}, bobStream: {EventGroupChanged}})

	// Audited changes notify once the transaction committed.
	if _, err := f.users.UpdateMe(ctx, annActor, MeUpdate{Theme: set(models.ThemeDark)}, ""); err != nil {
		t.Fatal(err)
	}
	check("UpdateMe", map[*EventStream][]string{annStream: {EventMeChanged}})
	if _, err := f.groups.UpdateGroup(ctx, LocalActor(), group.ID, GroupUpdate{Name: set("Writers")}, ""); err != nil {
		t.Fatal(err)
	}
	check("UpdateGroup", map[*EventStream][]string{admin: {EventGroupChanged}, bobStream: {EventGroupChanged}})

	// The end of a session ends its streams as revoked.
	if _, err := f.users.RevokeMySessions(ctx, annActor, false); err != nil {
		t.Fatal(err)
	}
	if !ended(annStream) || !annStream.Revoked() || ended(admin) {
		t.Errorf("after the session ended: ann ended %v, revoked %v; admin ended %v", ended(annStream), annStream.Revoked(), ended(admin))
	}

	// A stream that falls behind is closed.
	for range EventStreamBuffer + 1 {
		e.Publish(ctx, Event{Kind: EventSettingsChanged})
	}
	if !ended(bobStream) || bobStream.Revoked() || !ended(admin) || e.Streams() != 0 {
		t.Errorf("after an overflow: bob ended %v, admin ended %v, %d streams", ended(bobStream), ended(admin), e.Streams())
	}
}
