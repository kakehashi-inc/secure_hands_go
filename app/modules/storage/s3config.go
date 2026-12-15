package storage

import (
	"encoding/json/v2"
	"net"
	"net/url"
	"path/filepath"
	"strings"
)

// Values of the S3 options.
const (
	// DeliveryProxy sends the objects through the server.
	DeliveryProxy = "proxy"
	// DeliveryRedirect sends some downloads to a presigned URL.
	DeliveryRedirect = "redirect"
	// ChecksumWhenRequired sends and checks checksums only where the S3
	// API requires them.
	ChecksumWhenRequired = "when_required"
	// ChecksumWhenSupported sends and checks checksums wherever the S3 API
	// supports them (aws-chunked bodies with trailing checksums).
	ChecksumWhenSupported = "when_supported"
)

// Limits of the S3 settings.
const (
	maxRegionLength      = 64
	minBucketLength      = 3
	maxBucketLength      = 63
	maxPrefixLength      = 256
	maxAccessKeyIDLength = 128
	maxSecretLength      = 1024
	maxEndpointLength    = 1024
	maxCAFileLength      = 4096
)

// Rules of a ConfigProblem, the same words as the field rules of the API.
const (
	RuleRequired      = "required"
	RuleTooLong       = "too_long"
	RuleInvalidFormat = "invalid_format"
	RuleNotAllowed    = "not_allowed"
)

// S3Location is the place of the objects of an S3 backend, which never
// changes: stored as the location of the row of storage_backends.
type S3Location struct {
	// Endpoint is the base URL of the S3 service; empty for AWS, where the
	// region decides it.
	Endpoint string `json:"endpoint"`
	// AllowHTTP allows an http endpoint.
	AllowHTTP bool   `json:"allow_http"`
	Bucket    string `json:"bucket"`
	// Prefix is empty or ends with "/".
	Prefix string `json:"prefix"`
}

// S3Options are the connection settings of an S3 backend, which can change:
// stored as the options of the row of storage_backends.
type S3Options struct {
	Region    string `json:"region"`
	PathStyle bool   `json:"path_style"`
	// AccessKeyID is empty when the standard AWS credential chain is used.
	AccessKeyID string `json:"access_key_id"`
	// CAFile is empty or the absolute path of PEM CA certificates trusted
	// in addition to those of the system.
	CAFile   string `json:"ca_file"`
	Delivery string `json:"delivery"`
	Checksum string `json:"checksum"`
}

// S3Config is everything needed to reach an S3 backend.
type S3Config struct {
	Location S3Location
	Options  S3Options
	// Secret is the secret access key; empty with an empty AccessKeyID.
	Secret string
}

// ConfigProblem is one invalid S3 setting: the name of the field
// (location.bucket, options.region, secret, ...), the rule it breaks and a
// message for people.
type ConfigProblem struct {
	Field   string
	Rule    string
	Message string
}

// S3Input is an S3 configuration as given by a request or the command line,
// before it is checked: nil members are not given.
type S3Input struct {
	Endpoint    *string
	AllowHTTP   *bool
	Bucket      *string
	Prefix      *string
	Region      *string
	PathStyle   *bool
	AccessKeyID *string
	CAFile      *string
	Delivery    *string
	Checksum    *string
}

// NormalizeS3Location checks the location members of in and returns them in
// stored form: the endpoint with a lower-case scheme and host and without a
// default port or a final "/", and the prefix ending with "/" unless empty.
func NormalizeS3Location(in S3Input) (S3Location, []ConfigProblem) {
	var loc S3Location
	var problems []ConfigProblem
	add := func(field, rule, msg string) {
		problems = append(problems, ConfigProblem{Field: field, Rule: rule, Message: msg})
	}
	allowHTTP := in.AllowHTTP != nil && *in.AllowHTTP
	endpointOK := true
	if in.Endpoint != nil && *in.Endpoint != "" {
		ep, rule, msg := normalizeEndpoint(*in.Endpoint, allowHTTP)
		if rule != "" {
			add("location.endpoint", rule, msg)
			endpointOK = false
		}
		loc.Endpoint = ep
	}
	// allow_http is part of the location only for an http endpoint, so that
	// one place has one stored form.
	loc.AllowHTTP = strings.HasPrefix(loc.Endpoint, "http://")
	if allowHTTP && !loc.AllowHTTP && endpointOK {
		add("location.allow_http", RuleNotAllowed, "allow_http is only for an http endpoint")
	}
	switch {
	case in.Bucket == nil || *in.Bucket == "":
		add("location.bucket", RuleRequired, "the bucket is required")
	case len(*in.Bucket) < minBucketLength || len(*in.Bucket) > maxBucketLength ||
		strings.Trim(*in.Bucket, "abcdefghijklmnopqrstuvwxyz0123456789.-") != "":
		add("location.bucket", RuleInvalidFormat, "give 3 to 63 characters of lower-case letters, digits, '.' and '-'")
	default:
		loc.Bucket = *in.Bucket
	}
	if in.Prefix != nil && *in.Prefix != "" {
		p, rule, msg := normalizePrefix(*in.Prefix)
		if rule != "" {
			add("location.prefix", rule, msg)
		}
		loc.Prefix = p
	}
	return loc, problems
}

// normalizeEndpoint returns the stored form of the endpoint raw, or the rule
// and message of its problem.
func normalizeEndpoint(raw string, allowHTTP bool) (string, string, string) {
	if len(raw) > maxEndpointLength {
		return "", RuleTooLong, "the endpoint is too long"
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Opaque != "" {
		return "", RuleInvalidFormat, "give an https URL such as https://s3.example.org"
	}
	scheme := strings.ToLower(u.Scheme)
	switch {
	case scheme == "http" && !allowHTTP:
		return "", RuleNotAllowed, "an http endpoint needs allow_http"
	case scheme != "https" && scheme != "http":
		return "", RuleInvalidFormat, "give an https URL such as https://s3.example.org"
	case u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Trim(u.Path, "/") != "":
		return "", RuleInvalidFormat, "the endpoint takes no user, path, query or fragment"
	}
	host, port := u.Hostname(), u.Port()
	if host == "" {
		return "", RuleInvalidFormat, "the endpoint needs a host"
	}
	host = strings.ToLower(host)
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}
	h := host
	if strings.Contains(host, ":") {
		h = "[" + host + "]"
	}
	if port != "" {
		h = net.JoinHostPort(host, port)
	}
	return scheme + "://" + h, "", ""
}

// prefixChars are the characters of a prefix besides ASCII letters and
// digits.
const prefixChars = "!_.*'()/-"

// normalizePrefix returns the stored form of the prefix raw, or the rule and
// message of its problem. Empty segments and the segments "." and ".." are
// refused, so that no service maps two prefixes to the same keys.
func normalizePrefix(raw string) (string, string, string) {
	if strings.HasPrefix(raw, "/") {
		return "", RuleInvalidFormat, "the prefix must not start with /"
	}
	for _, c := range raw {
		if !(c < 0x80 && (c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			strings.ContainsRune(prefixChars, c))) {
			return "", RuleInvalidFormat, "the prefix may have letters, digits and " + prefixChars
		}
	}
	p := strings.TrimSuffix(raw, "/") + "/"
	for seg := range strings.SplitSeq(strings.TrimSuffix(p, "/"), "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", RuleInvalidFormat, "the prefix must not have empty, . or .. segments"
		}
	}
	if len(p) > maxPrefixLength {
		return "", RuleTooLong, "the prefix has more than 256 characters"
	}
	return p, "", ""
}

// NormalizeS3Options checks the option members of in over base (the
// current options of a row, or the zero value for a new one) and returns
// them in stored form. A path style that is not given and not in base is
// false for AWS (no endpoint) and true otherwise; the delivery and checksum
// default to proxy and when_required.
func NormalizeS3Options(in S3Input, base S3Options, loc S3Location) (S3Options, []ConfigProblem) {
	o := base
	var problems []ConfigProblem
	add := func(field, rule, msg string) {
		problems = append(problems, ConfigProblem{Field: field, Rule: rule, Message: msg})
	}
	if in.Region != nil {
		o.Region = *in.Region
	}
	switch {
	case o.Region == "":
		add("options.region", RuleRequired, "the region is required")
	case len(o.Region) > maxRegionLength:
		add("options.region", RuleTooLong, "the region has more than 64 characters")
	case strings.Trim(o.Region, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_") != "":
		add("options.region", RuleInvalidFormat, "the region may have letters, digits, '-' and '_'")
	}
	if in.PathStyle != nil {
		o.PathStyle = *in.PathStyle
	} else if base == (S3Options{}) {
		o.PathStyle = loc.Endpoint != ""
	}
	if in.AccessKeyID != nil {
		o.AccessKeyID = *in.AccessKeyID
	}
	switch {
	case len(o.AccessKeyID) > maxAccessKeyIDLength:
		add("options.access_key_id", RuleTooLong, "the access key ID has more than 128 characters")
	case !printableASCII(o.AccessKeyID):
		add("options.access_key_id", RuleInvalidFormat, "the access key ID may have printable ASCII characters only")
	}
	if in.CAFile != nil {
		o.CAFile = *in.CAFile
	}
	switch {
	case len(o.CAFile) > maxCAFileLength:
		add("options.ca_file", RuleTooLong, "the CA file path is too long")
	case o.CAFile != "" && !filepath.IsAbs(o.CAFile):
		add("options.ca_file", RuleInvalidFormat, "give the absolute path of the CA file")
	}
	if in.Delivery != nil {
		o.Delivery = *in.Delivery
	}
	switch o.Delivery {
	case "":
		o.Delivery = DeliveryProxy
	case DeliveryProxy, DeliveryRedirect:
	default:
		add("options.delivery", RuleInvalidFormat, "give proxy or redirect")
	}
	if in.Checksum != nil {
		o.Checksum = *in.Checksum
	}
	switch o.Checksum {
	case "":
		o.Checksum = ChecksumWhenRequired
	case ChecksumWhenRequired, ChecksumWhenSupported:
	default:
		add("options.checksum", RuleInvalidFormat, "give when_required or when_supported")
	}
	return o, problems
}

// CheckS3Secret checks that the access key ID and the secret are both set
// or both empty, and that the secret has no control characters.
func CheckS3Secret(o S3Options, secret string) []ConfigProblem {
	switch {
	case o.AccessKeyID != "" && secret == "":
		return []ConfigProblem{{Field: "secret", Rule: RuleRequired,
			Message: "the secret is required with an access key ID"}}
	case o.AccessKeyID == "" && secret != "":
		return []ConfigProblem{{Field: "options.access_key_id", Rule: RuleRequired,
			Message: "the access key ID is required with a secret"}}
	case len(secret) > maxSecretLength:
		return []ConfigProblem{{Field: "secret", Rule: RuleTooLong, Message: "the secret is too long"}}
	case !printableASCII(secret):
		return []ConfigProblem{{Field: "secret", Rule: RuleInvalidFormat,
			Message: "the secret may have printable ASCII characters only"}}
	}
	return nil
}

// printableASCII reports whether s has only ASCII characters from '!' to
// '~'.
func printableASCII(s string) bool {
	for i := range len(s) {
		if s[i] < '!' || s[i] > '~' {
			return false
		}
	}
	return true
}

// MarshalLocation returns the stored JSON of loc, with its keys in a fixed
// order.
func MarshalLocation(loc S3Location) (string, error) {
	b, err := json.Marshal(loc)
	return string(b), err
}

// MarshalOptions returns the stored JSON of o, with its keys in a fixed
// order.
func MarshalOptions(o S3Options) (string, error) {
	b, err := json.Marshal(o)
	return string(b), err
}

// ParseLocation reads the stored location of an S3 backend.
func ParseLocation(s string) (S3Location, error) {
	var loc S3Location
	err := json.Unmarshal([]byte(s), &loc)
	return loc, err
}

// ParseOptions reads the stored options of an S3 backend.
func ParseOptions(s string) (S3Options, error) {
	var o S3Options
	err := json.Unmarshal([]byte(s), &o)
	return o, err
}

// Nested reports whether a and b are in the same bucket of the same
// endpoint with one prefix starting the other, so that the objects of one
// would be among those of the other; equal locations are not nested.
func Nested(a, b S3Location) bool {
	if a.Endpoint != b.Endpoint || a.Bucket != b.Bucket || a.Prefix == b.Prefix {
		return false
	}
	return strings.HasPrefix(a.Prefix, b.Prefix) || strings.HasPrefix(b.Prefix, a.Prefix)
}

// OverlapsAtOtherEndpoint reports whether a and b have the same bucket at
// different endpoints with equal prefixes or one prefix starting the other.
// The two endpoints may be two services, or one service written in two
// ways (http and https of one host, or the default and an explicit
// endpoint of AWS), in which case the objects of one are among those of
// the other.
func OverlapsAtOtherEndpoint(a, b S3Location) bool {
	if a.Endpoint == b.Endpoint || a.Bucket != b.Bucket {
		return false
	}
	return strings.HasPrefix(a.Prefix, b.Prefix) || strings.HasPrefix(b.Prefix, a.Prefix)
}
