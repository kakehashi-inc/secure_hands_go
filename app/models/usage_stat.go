package models

import "context"

// UsageBucketSeconds is the length of one usage_stats bucket.
const UsageBucketSeconds = 900

// UsageStat is one row of usage_stats: the transfer counts of one 15-minute
// bucket (UTC).
type UsageStat struct {
	BucketStart    int64 // UNIX seconds, a multiple of UsageBucketSeconds
	Downloads      int64
	BytesSent      int64
	Uploads        int64
	BytesReceived  int64
	RequestUploads int64
}

// AddUsageStat adds the counts of s to its bucket, creating the bucket when
// missing.
func AddUsageStat(ctx context.Context, q Querier, s UsageStat) error {
	_, err := q.ExecContext(ctx,
		`INSERT INTO usage_stats (bucket_start, downloads, bytes_sent, uploads, bytes_received, request_uploads)
		 VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT (bucket_start) DO UPDATE SET
		     downloads = downloads + excluded.downloads,
		     bytes_sent = bytes_sent + excluded.bytes_sent,
		     uploads = uploads + excluded.uploads,
		     bytes_received = bytes_received + excluded.bytes_received,
		     request_uploads = request_uploads + excluded.request_uploads`,
		s.BucketStart, s.Downloads, s.BytesSent, s.Uploads, s.BytesReceived, s.RequestUploads)
	return err
}

// ListUsageStats returns the buckets that start in [from, to) ordered by
// start.
func ListUsageStats(ctx context.Context, q Querier, from, to int64) ([]UsageStat, error) {
	return queryRows(ctx, q, func(r rowScanner) (UsageStat, error) {
		var s UsageStat
		err := r.Scan(&s.BucketStart, &s.Downloads, &s.BytesSent, &s.Uploads, &s.BytesReceived, &s.RequestUploads)
		return s, err
	}, `SELECT bucket_start, downloads, bytes_sent, uploads, bytes_received, request_uploads
	      FROM usage_stats WHERE bucket_start >= ? AND bucket_start < ? ORDER BY bucket_start`, from, to)
}

// SumUsageStats returns the totals of every bucket and the start of the
// earliest bucket, or nil when there is none.
func SumUsageStats(ctx context.Context, q Querier) (UsageStat, *int64, error) {
	var s UsageStat
	var first *int64
	err := q.QueryRowContext(ctx,
		`SELECT coalesce(sum(downloads), 0), coalesce(sum(bytes_sent), 0), coalesce(sum(uploads), 0),
		        coalesce(sum(bytes_received), 0), coalesce(sum(request_uploads), 0), min(bucket_start)
		   FROM usage_stats`).
		Scan(&s.Downloads, &s.BytesSent, &s.Uploads, &s.BytesReceived, &s.RequestUploads, &first)
	return s, first, err
}
