// Package i18n holds the language and date-time formatting shared by the
// server and the CLI.
package i18n

import (
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"time"
)

// tableTimeLayout is the date-time form of CLI tables and lists.
const tableTimeLayout = "2006-01-02 15:04:05 -07:00"

// offsetRFC3339Layout is RFC 3339 to the second with the offset always
// written as digits, "+00:00" for UTC included.
const offsetRFC3339Layout = "2006-01-02T15:04:05-07:00"

// fileStampUTCLayout is the UTC time stamp in the names of backup files.
const fileStampUTCLayout = "20060102T150405Z"

// fileStampLayout is the local time stamp in the names of downloaded
// archives.
const fileStampLayout = "20060102-150405"

// mailTimeLayout is the date-time form in the text of mails, to the minute
// with the offset from UTC.
const mailTimeLayout = "2006-01-02 15:04 (UTC-07:00)"

// mailDateLayout is the RFC 5322 form of the Date header of mails.
const mailDateLayout = "Mon, 02 Jan 2006 15:04:05 -0700"

// tableHourLayout is the form of an hour in CLI tables, the date with the
// hour.
const tableHourLayout = "2006-01-02 15:00"

// utcOffsetLayout is the offset from UTC written after "UTC".
const utcOffsetLayout = "UTC-07:00"

// FileStamp renders t in loc as "YYYYMMDD-HHmmss", to the second.
func FileStamp(t time.Time, loc *time.Location) string {
	return t.In(loc).Format(fileStampLayout)
}

// FormatTableTime renders t in loc as "2006-01-02 15:04:05 -07:00".
func FormatTableTime(t time.Time, loc *time.Location) string {
	return t.In(loc).Format(tableTimeLayout)
}

// FormatTableDate renders the date of t in loc as "YYYY-MM-DD".
func FormatTableDate(t time.Time, loc *time.Location) string {
	return t.In(loc).Format(time.DateOnly)
}

// FormatTableHour renders the hour of t in loc as "YYYY-MM-DD HH:00".
func FormatTableHour(t time.Time, loc *time.Location) string {
	return t.In(loc).Format(tableHourLayout)
}

// FormatUTCOffset renders the offset from UTC of loc at t as "UTC+hh:mm",
// such as "UTC+09:00" or "UTC+00:00".
func FormatUTCOffset(t time.Time, loc *time.Location) string {
	return t.In(loc).Format(utcOffsetLayout)
}

// FormatRFC3339 renders t in loc as RFC 3339 to the second with a numeric
// offset, such as "2026-12-15T10:02:03+09:00" or "2026-12-15T01:02:03+00:00".
func FormatRFC3339(t time.Time, loc *time.Location) string {
	return t.Truncate(time.Second).In(loc).Format(offsetRFC3339Layout)
}

// MailTime renders t in loc as "YYYY-MM-DD HH:mm (UTC+hh:mm)", such as
// "2026-12-14 15:30 (UTC+09:00)" or "2026-12-14 06:30 (UTC+00:00)".
func MailTime(t time.Time, loc *time.Location) string {
	return t.In(loc).Format(mailTimeLayout)
}

// MailDateHeader renders t in UTC as the value of the Date header of a mail
// (RFC 5322), such as "Mon, 14 Dec 2026 06:30:00 +0000".
func MailDateHeader(t time.Time) string {
	return t.UTC().Format(mailDateLayout)
}

// FileStampUTC renders t in UTC as "YYYYMMDDTHHMMSSZ", to the second.
func FileStampUTC(t time.Time) string {
	return t.UTC().Format(fileStampUTCLayout)
}

// UTCTime is a point in time that JSON carries as UTC RFC 3339 to the second,
// such as "2026-12-14T00:00:00Z". Reading accepts RFC 3339 with an offset
// ("Z" or "+09:00") and converts it to UTC; a value without an offset is an
// error. A nil *UTCTime is JSON null.
type UTCTime struct {
	t time.Time
}

// NewUTCTime returns t as a UTCTime: in UTC, truncated to the second.
func NewUTCTime(t time.Time) UTCTime {
	return UTCTime{t: t.UTC().Truncate(time.Second)}
}

// OptionalUTCTime returns nil for the zero time and t as a *UTCTime
// otherwise.
func OptionalUTCTime(t time.Time) *UTCTime {
	if t.IsZero() {
		return nil
	}
	u := NewUTCTime(t)
	return &u
}

// Time returns the time held by u.
func (u UTCTime) Time() time.Time {
	return u.t
}

// String renders u as UTC RFC 3339 to the second.
func (u UTCTime) String() string {
	return u.t.UTC().Truncate(time.Second).Format(time.RFC3339)
}

// MarshalJSONTo writes u as a JSON string in UTC RFC 3339 to the second.
func (u UTCTime) MarshalJSONTo(enc *jsontext.Encoder) error {
	return enc.WriteToken(jsontext.String(u.String()))
}

// UnmarshalJSONFrom reads a JSON string in RFC 3339 with an offset and stores
// it in UTC. JSON null leaves u unchanged.
func (u *UTCTime) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	tok, err := dec.ReadToken()
	if err != nil {
		return err
	}
	switch tok.Kind() {
	case 'n':
		return nil
	case '"':
	default:
		return errors.New("a date-time must be a JSON string")
	}
	t, err := time.Parse(time.RFC3339, tok.String())
	if err != nil {
		return fmt.Errorf("a date-time must be RFC 3339 with an offset: %q", tok.String())
	}
	u.t = t.UTC()
	return nil
}
