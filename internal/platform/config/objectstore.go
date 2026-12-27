package config

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ObjectStore is the R2 connection (the Express backend's R2_* variables).
type ObjectStore struct {
	Enabled         bool
	Endpoint        string // R2_ENDPOINT
	AccessKeyID     string // R2_ACCESS_KEY_ID
	SecretAccessKey string // R2_SECRET_ACCESS_KEY
	Bucket          string // R2_BUCKET_NAME
	UploadExpiry    time.Duration
	ViewExpiry      time.Duration
}

func loadObjectStore(get func(string, string) string) (ObjectStore, []error) {
	o := ObjectStore{Endpoint: get("R2_ENDPOINT", ""), AccessKeyID: get("R2_ACCESS_KEY_ID", ""),
		SecretAccessKey: get("R2_SECRET_ACCESS_KEY", ""), Bucket: get("R2_BUCKET_NAME", "")}
	set := 0
	for _, v := range []string{o.Endpoint, o.AccessKeyID, o.SecretAccessKey, o.Bucket} {
		if v != "" {
			set++
		}
	}
	if set == 0 {
		return o, nil
	}
	var errs []error
	if set != 4 {
		errs = append(errs, fmt.Errorf("R2_ENDPOINT, R2_ACCESS_KEY_ID, R2_SECRET_ACCESS_KEY and R2_BUCKET_NAME must be set together"))
	}
	if u, err := url.Parse(o.Endpoint); o.Endpoint != "" && (err != nil || u.Scheme == "" || u.Host == "") {
		errs = append(errs, fmt.Errorf("R2_ENDPOINT: not a URL"))
	}
	secs := func(name, def string) time.Duration {
		n, err := strconv.Atoi(get(name, def))
		if err != nil || n <= 0 {
			errs = append(errs, fmt.Errorf("%s: a positive number of seconds", name))
			return 0
		}
		return time.Duration(n) * time.Second
	}
	o.UploadExpiry, o.ViewExpiry = secs("R2_UPLOAD_EXPIRY_SECONDS", "300"), secs("R2_VIEW_EXPIRY_SECONDS", "3600")
	o.Enabled = len(errs) == 0
	return o, errs
}

// PublicStore is the public media bucket (the Express backend's R2_PUBLIC_*
// variables; Go ADR-0007).
type PublicStore struct {
	Enabled         bool
	Endpoint        string // R2_PUBLIC_ENDPOINT: the account endpoint, no bucket
	AccessKeyID     string // R2_PUBLIC_ACCESS_KEY_ID
	SecretAccessKey string // R2_PUBLIC_SECRET_ACCESS_KEY
	Bucket          string // R2_PUBLIC_BUCKET_NAME
	Origin          string // R2_PUBLIC_CDN_URL: where the files are served
}

func loadPublicStore(get func(string, string) string) (PublicStore, []error) {
	o := PublicStore{Endpoint: get("R2_PUBLIC_ENDPOINT", ""), AccessKeyID: get("R2_PUBLIC_ACCESS_KEY_ID", ""),
		SecretAccessKey: get("R2_PUBLIC_SECRET_ACCESS_KEY", ""), Bucket: get("R2_PUBLIC_BUCKET_NAME", ""), Origin: get("R2_PUBLIC_CDN_URL", "")}
	set := 0
	for _, v := range []string{o.Endpoint, o.AccessKeyID, o.SecretAccessKey, o.Bucket, o.Origin} {
		if v != "" {
			set++
		}
	}
	if set == 0 {
		return o, nil
	}
	var errs []error
	if set != 5 {
		errs = append(errs, fmt.Errorf("R2_PUBLIC_ENDPOINT, R2_PUBLIC_ACCESS_KEY_ID, R2_PUBLIC_SECRET_ACCESS_KEY, R2_PUBLIC_BUCKET_NAME and R2_PUBLIC_CDN_URL must be set together"))
	}
	endpoint, err := url.Parse(o.Endpoint)
	if o.Endpoint != "" && (err != nil || endpoint.Scheme == "" || endpoint.Host == "" || strings.Trim(endpoint.Path, "/") != "") {
		errs = append(errs, fmt.Errorf("R2_PUBLIC_ENDPOINT: must be the account endpoint, without a bucket or path"))
	}
	origin, err := url.Parse(o.Origin)
	if o.Origin != "" && (err != nil || origin.Scheme == "" || origin.Host == "" || strings.HasSuffix(origin.Hostname(), ".r2.cloudflarestorage.com")) {
		errs = append(errs, fmt.Errorf("R2_PUBLIC_CDN_URL: must be where the public files are served, not the storage API"))
	}
	o.Enabled = len(errs) == 0
	return o, errs
}

// Storefront is the customer app's cache endpoint.
type Storefront struct {
	URL    string // CUSTOMER_APP_URL, its origin
	Secret string // STOREFRONT_REVALIDATE_SECRET, shared with it
}
