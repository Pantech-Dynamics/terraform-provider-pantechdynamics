package client

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// Object storage (closed beta): S3-compatible buckets and the access keys that
// reach them.

const (
	// CodeBucketNotFound is the 404 for an unknown bucket. It counts as
	// ErrNotFound.
	CodeBucketNotFound = "BUCKET_NOT_FOUND"
	// CodeObjectStorageKeyNotFound is the 404 for an unknown access key. It
	// counts as ErrNotFound.
	CodeObjectStorageKeyNotFound = "OBJECT_STORAGE_KEY_NOT_FOUND"
	// CodeBucketShareNotFound is the 404 for an unknown bucket share. It
	// counts as ErrNotFound.
	CodeBucketShareNotFound = "BUCKET_SHARE_NOT_FOUND"
	// CodeBucketNotificationNotFound is the 404 for an unknown bucket
	// notification rule. It counts as ErrNotFound.
	CodeBucketNotificationNotFound = "BUCKET_NOTIFICATION_NOT_FOUND"
	// CodeBucketDomainNotFound is the 404 for an unknown bucket custom domain.
	// It counts as ErrNotFound.
	CodeBucketDomainNotFound = "BUCKET_DOMAIN_NOT_FOUND"
	// CodeObjectStorageNotEnabled refuses every call from an organization
	// outside the closed beta.
	CodeObjectStorageNotEnabled = "OBJECT_STORAGE_NOT_ENABLED"
	// CodePublicAccessBlocked refuses making buckets or objects public while
	// organization-wide Block All Public Access is enabled.
	CodePublicAccessBlocked = "PUBLIC_ACCESS_BLOCKED"
	// CodeSSES3Unavailable is returned when default server-side encryption is
	// not offered in the bucket's region.
	CodeSSES3Unavailable = "SSE_S3_UNAVAILABLE"

	// BucketActive is a bucket the store holds with every change applied.
	BucketActive = "active"
	// BucketDeleting is a deleted bucket: it no longer serves or bills, and
	// its objects are removed after a grace period.
	BucketDeleting = "deleting"
	// BucketFailed is a bucket the store could not create.
	BucketFailed = "failed"

	// BucketEncryptionNone disables default server-side encryption.
	BucketEncryptionNone = "none"
	// BucketEncryptionSSES3 enables default server-side encryption for new
	// objects.
	BucketEncryptionSSES3 = "sse_s3"

	// ObjectStoragePermReadWrite grants read, list, write and delete access.
	ObjectStoragePermReadWrite = "read_write"
	// ObjectStoragePermReadOnly grants read and list access only.
	ObjectStoragePermReadOnly = "read_only"
	// ObjectStoragePermWriteOnly grants upload access only.
	ObjectStoragePermWriteOnly = "write_only"

	// BucketNotificationEventCreated fires when an object is created.
	BucketNotificationEventCreated = "object.created"
	// BucketNotificationEventRemoved fires when an object is removed.
	BucketNotificationEventRemoved = "object.removed"

	// BucketNotificationTargetWebhook delivers bucket events to a webhook.
	BucketNotificationTargetWebhook = "webhook"
	// BucketNotificationTargetFunction invokes a function on bucket events.
	BucketNotificationTargetFunction = "function"

	// ObjectLockModeGovernance allows privileged users to override retention.
	ObjectLockModeGovernance = "GOVERNANCE"
	// ObjectLockModeCompliance forbids any override until retention expires.
	ObjectLockModeCompliance = "COMPLIANCE"
)

// Bucket is an object storage bucket. QuotaBytes 0 is no limit. State is
// provisioning, active, updating, deleting, failed or unknown.
type Bucket struct {
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	Region         string     `json:"region"`
	Endpoint       string     `json:"endpoint"`
	QuotaBytes     int64      `json:"quota_bytes"`
	SizeBytes      int64      `json:"size_bytes"`
	ObjectCount    int64      `json:"object_count"`
	Versioning     bool       `json:"versioning"`
	ObjectLock     bool       `json:"object_lock"`
	Encryption     string     `json:"encryption"`
	PublicPrefixes []string   `json:"public_prefixes"`
	State          string     `json:"state"`
	CreatedAt      *time.Time `json:"created_at"`
	// OperationID is set on a create or update the store still has to apply.
	OperationID *string `json:"operation_id,omitempty"`
}

// ObjectStorageLimits describes per-organization limits when set.
type ObjectStorageLimits struct {
	MaxBuckets      int64 `json:"max_buckets"`
	MaxStorageBytes int64 `json:"max_storage_bytes"`
	MaxObjects      int64 `json:"max_objects"`
}

// ObjectStorageStatus reports whether object storage is enabled for the
// organization and its default endpoint and capabilities.
type ObjectStorageStatus struct {
	Enabled             bool                 `json:"enabled"`
	Endpoint            string               `json:"endpoint"`
	Beta                bool                 `json:"beta"`
	DirectUploadEnabled bool                 `json:"direct_upload_enabled"`
	BlockPublicAccess   *bool                `json:"block_public_access"`
	Limits              *ObjectStorageLimits `json:"limits"`
}

// ObjectStorageSettings holds organization-wide object storage settings.
type ObjectStorageSettings struct {
	BlockPublicAccess bool `json:"block_public_access"`
}

// BucketStats holds live stored bytes and object count for a bucket.
type BucketStats struct {
	SizeBytes   int64 `json:"size_bytes"`
	ObjectCount int64 `json:"object_count"`
}

// BucketCORSRule is one cross-origin resource sharing rule on a bucket.
type BucketCORSRule struct {
	ID             string   `json:"id"`
	AllowedOrigins []string `json:"allowed_origins"`
	AllowedMethods []string `json:"allowed_methods"`
	AllowedHeaders []string `json:"allowed_headers"`
	ExposeHeaders  []string `json:"expose_headers"`
	MaxAgeSeconds  int64    `json:"max_age_seconds"`
}

type bucketCORSEnvelope struct {
	Rules []BucketCORSRule `json:"rules"`
}

// BucketLifecycleRule is one expiration or cleanup rule on a bucket.
type BucketLifecycleRule struct {
	ID                           string `json:"id"`
	Prefix                       string `json:"prefix"`
	Enabled                      bool   `json:"enabled"`
	ExpirationDays               int64  `json:"expiration_days"`
	NoncurrentExpirationDays     int64  `json:"noncurrent_expiration_days"`
	AbortIncompleteMultipartDays int64  `json:"abort_incomplete_multipart_days"`
	ExpiredObjectDeleteMarker    bool   `json:"expired_object_delete_marker"`
}

type bucketLifecycleEnvelope struct {
	Rules []BucketLifecycleRule `json:"rules"`
}

// BucketTag is one key-value tag on a bucket.
type BucketTag struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type bucketTagsEnvelope struct {
	Tags []BucketTag `json:"tags"`
}

// BucketObjectLock holds default retention settings for an object-lock bucket.
type BucketObjectLock struct {
	Enabled bool   `json:"enabled"`
	Mode    string `json:"mode"`
	Days    int64  `json:"days"`
	Years   int64  `json:"years"`
}

// CreateBucketRequest adds a bucket. An empty Region is the default one.
type CreateBucketRequest struct {
	Name           string   `json:"name"`
	Region         string   `json:"region,omitempty"`
	QuotaBytes     int64    `json:"quota_bytes,omitempty"`
	Versioning     bool     `json:"versioning"`
	ObjectLock     bool     `json:"object_lock"`
	Encryption     string   `json:"encryption,omitempty"`
	PublicPrefixes []string `json:"public_prefixes,omitempty"`
}

// UpdateBucketRequest changes the fields that are set. PublicPrefixes, when
// set, replaces them; an empty list makes the bucket wholly private.
type UpdateBucketRequest struct {
	QuotaBytes     *int64    `json:"quota_bytes,omitempty"`
	Versioning     *bool     `json:"versioning,omitempty"`
	Encryption     *string   `json:"encryption,omitempty"`
	PublicPrefixes *[]string `json:"public_prefixes,omitempty"`
}

// ObjectStorageKey is an S3 access key. The secret is never part of it,
// except in the create response (see ObjectStorageKeyWithSecret).
type ObjectStorageKey struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Region      string     `json:"region"`
	AccessKeyID string     `json:"access_key_id"`
	ReadOnly    bool       `json:"read_only"`
	Permissions string     `json:"permissions"`
	Buckets     []string   `json:"buckets"`
	Prefixes    []string   `json:"prefixes"`
	ExpiresAt   *string    `json:"expires_at"`
	CreatedAt   *time.Time `json:"created_at"`
}

// ObjectStorageKeyWithSecret is the create response.
type ObjectStorageKeyWithSecret struct {
	ObjectStorageKey
	SecretAccessKey string `json:"secret_access_key"`
	Endpoint        string `json:"endpoint"`
}

// CreateObjectStorageKeyRequest adds an access key. Empty Buckets means every
// bucket in the organization; empty Prefixes means every object key.
type CreateObjectStorageKeyRequest struct {
	Name        string   `json:"name"`
	Region      string   `json:"region,omitempty"`
	ReadOnly    bool     `json:"read_only,omitempty"`
	Permissions string   `json:"permissions,omitempty"`
	Buckets     []string `json:"buckets,omitempty"`
	Prefixes    []string `json:"prefixes,omitempty"`
	ExpiresAt   *string  `json:"expires_at,omitempty"`
}

// SharedBucket is a bucket shared with the caller's organization by another
// organization.
type SharedBucket struct {
	ShareID             string     `json:"share_id"`
	BucketID            string     `json:"bucket_id"`
	BucketName          string     `json:"bucket_name"`
	Region              string     `json:"region"`
	Endpoint            string     `json:"endpoint"`
	OwnerOrganizationID string     `json:"owner_organization_id"`
	Permissions         string     `json:"permissions"`
	Prefixes            []string   `json:"prefixes"`
	ExpiresAt           *string    `json:"expires_at"`
	CreatedAt           *time.Time `json:"created_at"`
	S3BucketRef         string     `json:"s3_bucket_ref"`
}

// BucketShare is a cross-organization access grant configured on a bucket.
type BucketShare struct {
	ID                    string     `json:"id"`
	BucketID              string     `json:"bucket_id"`
	OwnerOrganizationID   string     `json:"owner_organization_id"`
	GranteeOrganizationID string     `json:"grantee_organization_id"`
	Permissions           string     `json:"permissions"`
	Prefixes              []string   `json:"prefixes"`
	ExpiresAt             *string    `json:"expires_at"`
	RevokedAt             *time.Time `json:"revoked_at"`
	CreatedAt             *time.Time `json:"created_at"`
	UpdatedAt             *time.Time `json:"updated_at"`
}

// CreateBucketShareRequest grants another organization access to a bucket.
type CreateBucketShareRequest struct {
	GranteeOrganizationID string   `json:"grantee_organization_id"`
	Permissions           string   `json:"permissions"`
	Prefixes              []string `json:"prefixes,omitempty"`
	ExpiresAt             *string  `json:"expires_at,omitempty"`
}

// BucketNotification is an object event notification rule on a bucket.
type BucketNotification struct {
	ID         string     `json:"id"`
	BucketID   string     `json:"bucket_id"`
	Name       string     `json:"name"`
	Events     []string   `json:"events"`
	Prefix     string     `json:"prefix"`
	Suffix     string     `json:"suffix"`
	TargetType string     `json:"target_type"`
	TargetID   string     `json:"target_id"`
	Enabled    bool       `json:"enabled"`
	CreatedAt  *time.Time `json:"created_at"`
	UpdatedAt  *time.Time `json:"updated_at"`
}

// CreateBucketNotificationRequest subscribes a webhook or function to bucket
// object events.
type CreateBucketNotificationRequest struct {
	Name       string   `json:"name"`
	Events     []string `json:"events"`
	Prefix     string   `json:"prefix,omitempty"`
	Suffix     string   `json:"suffix,omitempty"`
	TargetType string   `json:"target_type"`
	TargetID   string   `json:"target_id"`
	Enabled    *bool    `json:"enabled,omitempty"`
}

// UpdateBucketNotificationRequest changes the fields that are set on a
// notification rule.
type UpdateBucketNotificationRequest struct {
	Events  *[]string `json:"events,omitempty"`
	Prefix  *string   `json:"prefix,omitempty"`
	Suffix  *string   `json:"suffix,omitempty"`
	Enabled *bool     `json:"enabled,omitempty"`
}

// BucketDomain is a custom domain and static website binding on a bucket.
type BucketDomain struct {
	ID              string     `json:"id"`
	BucketID        string     `json:"bucket_id"`
	Hostname        string     `json:"hostname"`
	CertificateID   string     `json:"certificate_id"`
	IndexDocument   string     `json:"index_document"`
	ErrorDocument   string     `json:"error_document"`
	SPAMode         bool       `json:"spa_mode"`
	CacheTTLSeconds int64      `json:"cache_ttl_seconds"`
	Status          string     `json:"status"`
	CreatedAt       *time.Time `json:"created_at"`
	UpdatedAt       *time.Time `json:"updated_at"`
}

// CreateBucketDomainRequest attaches a custom hostname and static website
// settings to a bucket.
type CreateBucketDomainRequest struct {
	Hostname        string  `json:"hostname"`
	CertificateID   string  `json:"certificate_id"`
	IndexDocument   *string `json:"index_document,omitempty"`
	ErrorDocument   string  `json:"error_document,omitempty"`
	SPAMode         bool    `json:"spa_mode"`
	CacheTTLSeconds *int64  `json:"cache_ttl_seconds,omitempty"`
}

// UpdateBucketDomainRequest changes the fields that are set on a bucket custom
// domain.
type UpdateBucketDomainRequest struct {
	CertificateID   *string `json:"certificate_id,omitempty"`
	IndexDocument   *string `json:"index_document,omitempty"`
	ErrorDocument   *string `json:"error_document,omitempty"`
	SPAMode         *bool   `json:"spa_mode,omitempty"`
	CacheTTLSeconds *int64  `json:"cache_ttl_seconds,omitempty"`
}

func bucketPath(id string) string { return "/buckets/" + url.PathEscape(id) }

// GetObjectStorageStatus returns the organization's object storage status.
func (c *Client) GetObjectStorageStatus(ctx context.Context) (*ObjectStorageStatus, error) {
	var st ObjectStorageStatus
	if err := c.do(ctx, http.MethodGet, "/object-storage", nil, &st); err != nil {
		return nil, fmt.Errorf("getting object storage status: %w", err)
	}
	return &st, nil
}

// UpdateObjectStorageSettings turns organization-wide Block All Public Access
// on or off. Setting a boolean value is idempotent and safe to retry.
func (c *Client) UpdateObjectStorageSettings(ctx context.Context, blockPublicAccess bool) (*ObjectStorageSettings, error) {
	req := ObjectStorageSettings{BlockPublicAccess: blockPublicAccess}
	var out ObjectStorageSettings
	if err := c.do(ctx, http.MethodPatch, "/object-storage/settings", req, &out, replaySafe()); err != nil {
		return nil, fmt.Errorf("updating object storage settings: %w", err)
	}
	return &out, nil
}

// CreateBucket adds a bucket. A replayed create answers the original, so it is
// retried on gateway errors.
func (c *Client) CreateBucket(ctx context.Context, req CreateBucketRequest) (*Bucket, error) {
	var b Bucket
	if err := c.do(ctx, http.MethodPost, "/buckets", req, &b, replaySafe()); err != nil {
		return nil, fmt.Errorf("creating bucket: %w", err)
	}
	return &b, nil
}

// GetBucket returns one bucket, or ErrNotFound.
func (c *Client) GetBucket(ctx context.Context, id string) (*Bucket, error) {
	var b Bucket
	if err := c.do(ctx, http.MethodGet, bucketPath(id), nil, &b); err != nil {
		return nil, fmt.Errorf("getting bucket %s: %w", id, err)
	}
	return &b, nil
}

// ListBuckets returns every bucket.
func (c *Client) ListBuckets(ctx context.Context) ([]Bucket, error) {
	buckets, err := listAll[Bucket](ctx, c, "/buckets")
	if err != nil {
		return nil, fmt.Errorf("listing buckets: %w", err)
	}
	return buckets, nil
}

// UpdateBucket changes the fields set in req.
func (c *Client) UpdateBucket(ctx context.Context, id string, req UpdateBucketRequest) (*Bucket, error) {
	var b Bucket
	if err := c.do(ctx, http.MethodPatch, bucketPath(id), req, &b, replaySafe()); err != nil {
		return nil, fmt.Errorf("updating bucket %s: %w", id, err)
	}
	return &b, nil
}

// DeleteBucket deletes a bucket. force deletes its objects too; without it a
// bucket that holds objects is refused with BUCKET_NOT_EMPTY. It returns
// ErrNotFound when the bucket is already gone, which callers treat as success.
func (c *Client) DeleteBucket(ctx context.Context, id string, force bool) error {
	path := bucketPath(id)
	if force {
		path += "?force=true"
	}
	if err := c.do(ctx, http.MethodDelete, path, nil, nil, replaySafe()); err != nil {
		return fmt.Errorf("deleting bucket %s: %w", id, err)
	}
	return nil
}

// GetBucketStats returns live stored bytes and object count for a bucket.
func (c *Client) GetBucketStats(ctx context.Context, id string) (*BucketStats, error) {
	var st BucketStats
	if err := c.do(ctx, http.MethodGet, bucketPath(id)+"/stats", nil, &st); err != nil {
		return nil, fmt.Errorf("getting stats for bucket %s: %w", id, err)
	}
	return &st, nil
}

// GetBucketCORS returns the bucket's CORS rules.
func (c *Client) GetBucketCORS(ctx context.Context, id string) ([]BucketCORSRule, error) {
	var env bucketCORSEnvelope
	if err := c.do(ctx, http.MethodGet, bucketPath(id)+"/cors", nil, &env); err != nil {
		return nil, fmt.Errorf("getting CORS rules for bucket %s: %w", id, err)
	}
	return env.Rules, nil
}

// PutBucketCORS replaces the bucket's CORS rules. It replays on the same
// Idempotency-Key.
func (c *Client) PutBucketCORS(ctx context.Context, id string, rules []BucketCORSRule) ([]BucketCORSRule, error) {
	normalized := make([]BucketCORSRule, 0, len(rules))
	for _, r := range rules {
		normalized = append(normalized, BucketCORSRule{
			ID:             r.ID,
			AllowedOrigins: nonNilStrings(r.AllowedOrigins),
			AllowedMethods: nonNilStrings(r.AllowedMethods),
			AllowedHeaders: nonNilStrings(r.AllowedHeaders),
			ExposeHeaders:  nonNilStrings(r.ExposeHeaders),
			MaxAgeSeconds:  r.MaxAgeSeconds,
		})
	}
	var env bucketCORSEnvelope
	if err := c.do(ctx, http.MethodPut, bucketPath(id)+"/cors", bucketCORSEnvelope{Rules: normalized}, &env, replaySafe()); err != nil {
		return nil, fmt.Errorf("updating CORS rules for bucket %s: %w", id, err)
	}
	return env.Rules, nil
}

// GetBucketLifecycle returns the bucket's lifecycle rules.
func (c *Client) GetBucketLifecycle(ctx context.Context, id string) ([]BucketLifecycleRule, error) {
	var env bucketLifecycleEnvelope
	if err := c.do(ctx, http.MethodGet, bucketPath(id)+"/lifecycle", nil, &env); err != nil {
		return nil, fmt.Errorf("getting lifecycle rules for bucket %s: %w", id, err)
	}
	return env.Rules, nil
}

// PutBucketLifecycle replaces the bucket's lifecycle rules. It replays on the
// same Idempotency-Key.
func (c *Client) PutBucketLifecycle(ctx context.Context, id string, rules []BucketLifecycleRule) ([]BucketLifecycleRule, error) {
	if rules == nil {
		rules = []BucketLifecycleRule{}
	}
	var env bucketLifecycleEnvelope
	if err := c.do(ctx, http.MethodPut, bucketPath(id)+"/lifecycle", bucketLifecycleEnvelope{Rules: rules}, &env, replaySafe()); err != nil {
		return nil, fmt.Errorf("updating lifecycle rules for bucket %s: %w", id, err)
	}
	return env.Rules, nil
}

// GetBucketTags returns the key-value tags set on a bucket.
func (c *Client) GetBucketTags(ctx context.Context, id string) ([]BucketTag, error) {
	var env bucketTagsEnvelope
	if err := c.do(ctx, http.MethodGet, bucketPath(id)+"/tags", nil, &env); err != nil {
		return nil, fmt.Errorf("getting tags for bucket %s: %w", id, err)
	}
	return env.Tags, nil
}

// PutBucketTags replaces the key-value tags on a bucket. It replays on the same
// Idempotency-Key.
func (c *Client) PutBucketTags(ctx context.Context, id string, tags []BucketTag) ([]BucketTag, error) {
	if tags == nil {
		tags = []BucketTag{}
	}
	var env bucketTagsEnvelope
	if err := c.do(ctx, http.MethodPut, bucketPath(id)+"/tags", bucketTagsEnvelope{Tags: tags}, &env, replaySafe()); err != nil {
		return nil, fmt.Errorf("updating tags for bucket %s: %w", id, err)
	}
	return env.Tags, nil
}

// GetBucketObjectLock returns default retention settings for an object-lock
// bucket.
func (c *Client) GetBucketObjectLock(ctx context.Context, id string) (*BucketObjectLock, error) {
	var cfg BucketObjectLock
	if err := c.do(ctx, http.MethodGet, bucketPath(id)+"/object-lock", nil, &cfg); err != nil {
		return nil, fmt.Errorf("getting object lock for bucket %s: %w", id, err)
	}
	return &cfg, nil
}

// PutBucketObjectLock sets default retention settings for an object-lock
// bucket. It replays on the same Idempotency-Key.
func (c *Client) PutBucketObjectLock(ctx context.Context, id string, cfg BucketObjectLock) (*BucketObjectLock, error) {
	var out BucketObjectLock
	if err := c.do(ctx, http.MethodPut, bucketPath(id)+"/object-lock", cfg, &out, replaySafe()); err != nil {
		return nil, fmt.Errorf("updating object lock for bucket %s: %w", id, err)
	}
	return &out, nil
}

func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// ListObjectStorageKeys returns every live access key, without secrets.
func (c *Client) ListObjectStorageKeys(ctx context.Context) ([]ObjectStorageKey, error) {
	keys, err := listAll[ObjectStorageKey](ctx, c, "/object-storage/keys")
	if err != nil {
		return nil, fmt.Errorf("listing object storage keys: %w", err)
	}
	return keys, nil
}

// CreateObjectStorageKey adds an access key. It is not retried: the secret is
// in the first response only.
func (c *Client) CreateObjectStorageKey(ctx context.Context, req CreateObjectStorageKeyRequest) (*ObjectStorageKeyWithSecret, error) {
	var k ObjectStorageKeyWithSecret
	if err := c.do(ctx, http.MethodPost, "/object-storage/keys", req, &k); err != nil {
		return nil, fmt.Errorf("creating object storage key: %w", err)
	}
	return &k, nil
}

// DeleteObjectStorageKey revokes an access key. It returns ErrNotFound when
// the key is already gone, which callers treat as success.
func (c *Client) DeleteObjectStorageKey(ctx context.Context, id string) error {
	if err := c.do(ctx, http.MethodDelete, "/object-storage/keys/"+url.PathEscape(id), nil, nil, replaySafe()); err != nil {
		return fmt.Errorf("revoking object storage key %s: %w", id, err)
	}
	return nil
}

// ListSharedBuckets returns every bucket shared with the caller's organization.
func (c *Client) ListSharedBuckets(ctx context.Context) ([]SharedBucket, error) {
	buckets, err := listAll[SharedBucket](ctx, c, "/buckets/shared")
	if err != nil {
		return nil, fmt.Errorf("listing shared buckets: %w", err)
	}
	return buckets, nil
}

// ListBucketShares returns active cross-organization shares on a bucket.
func (c *Client) ListBucketShares(ctx context.Context, bucketID string) ([]BucketShare, error) {
	shares, err := listAll[BucketShare](ctx, c, bucketPath(bucketID)+"/shares")
	if err != nil {
		return nil, fmt.Errorf("listing shares for bucket %s: %w", bucketID, err)
	}
	return shares, nil
}

// CreateBucketShare grants another organization access to a bucket.
func (c *Client) CreateBucketShare(ctx context.Context, bucketID string, req CreateBucketShareRequest) (*BucketShare, error) {
	var out BucketShare
	if err := c.do(ctx, http.MethodPost, bucketPath(bucketID)+"/shares", req, &out); err != nil {
		return nil, fmt.Errorf("creating share on bucket %s: %w", bucketID, err)
	}
	return &out, nil
}

// RevokeBucketShare revokes a cross-organization share on a bucket. It returns
// ErrNotFound when the bucket or share is already gone.
func (c *Client) RevokeBucketShare(ctx context.Context, bucketID, shareID string) error {
	path := bucketPath(bucketID) + "/shares/" + url.PathEscape(shareID)
	if err := c.do(ctx, http.MethodDelete, path, nil, nil, replaySafe()); err != nil {
		return fmt.Errorf("revoking share %s on bucket %s: %w", shareID, bucketID, err)
	}
	return nil
}

// ListBucketNotifications returns object event notification rules on a bucket.
func (c *Client) ListBucketNotifications(ctx context.Context, bucketID string) ([]BucketNotification, error) {
	rules, err := listAll[BucketNotification](ctx, c, bucketPath(bucketID)+"/notifications")
	if err != nil {
		return nil, fmt.Errorf("listing notifications for bucket %s: %w", bucketID, err)
	}
	return rules, nil
}

// CreateBucketNotification adds an object event notification rule to a bucket.
func (c *Client) CreateBucketNotification(ctx context.Context, bucketID string, req CreateBucketNotificationRequest) (*BucketNotification, error) {
	var out BucketNotification
	if err := c.do(ctx, http.MethodPost, bucketPath(bucketID)+"/notifications", req, &out); err != nil {
		return nil, fmt.Errorf("creating notification on bucket %s: %w", bucketID, err)
	}
	return &out, nil
}

// UpdateBucketNotification updates an existing notification rule on a bucket.
func (c *Client) UpdateBucketNotification(ctx context.Context, bucketID, notificationID string, req UpdateBucketNotificationRequest) (*BucketNotification, error) {
	path := bucketPath(bucketID) + "/notifications/" + url.PathEscape(notificationID)
	var out BucketNotification
	if err := c.do(ctx, http.MethodPatch, path, req, &out, replaySafe()); err != nil {
		return nil, fmt.Errorf("updating notification %s on bucket %s: %w", notificationID, bucketID, err)
	}
	return &out, nil
}

// DeleteBucketNotification deletes an object notification rule from a bucket.
// It returns ErrNotFound when the bucket or notification is already gone.
func (c *Client) DeleteBucketNotification(ctx context.Context, bucketID, notificationID string) error {
	path := bucketPath(bucketID) + "/notifications/" + url.PathEscape(notificationID)
	if err := c.do(ctx, http.MethodDelete, path, nil, nil, replaySafe()); err != nil {
		return fmt.Errorf("deleting notification %s on bucket %s: %w", notificationID, bucketID, err)
	}
	return nil
}

// ListBucketDomains returns custom domains attached to a bucket.
func (c *Client) ListBucketDomains(ctx context.Context, bucketID string) ([]BucketDomain, error) {
	domains, err := listAll[BucketDomain](ctx, c, bucketPath(bucketID)+"/domains")
	if err != nil {
		return nil, fmt.Errorf("listing domains for bucket %s: %w", bucketID, err)
	}
	return domains, nil
}

// CreateBucketDomain attaches a custom domain to a bucket.
func (c *Client) CreateBucketDomain(ctx context.Context, bucketID string, req CreateBucketDomainRequest) (*BucketDomain, error) {
	var out BucketDomain
	if err := c.do(ctx, http.MethodPost, bucketPath(bucketID)+"/domains", req, &out); err != nil {
		return nil, fmt.Errorf("creating domain on bucket %s: %w", bucketID, err)
	}
	return &out, nil
}

// UpdateBucketDomain updates the TLS certificate or website settings on a
// bucket custom domain.
func (c *Client) UpdateBucketDomain(ctx context.Context, bucketID, domainID string, req UpdateBucketDomainRequest) (*BucketDomain, error) {
	path := bucketPath(bucketID) + "/domains/" + url.PathEscape(domainID)
	var out BucketDomain
	if err := c.do(ctx, http.MethodPatch, path, req, &out, replaySafe()); err != nil {
		return nil, fmt.Errorf("updating domain %s on bucket %s: %w", domainID, bucketID, err)
	}
	return &out, nil
}

// DeleteBucketDomain detaches a custom domain from a bucket. It returns
// ErrNotFound when the bucket or domain is already gone.
func (c *Client) DeleteBucketDomain(ctx context.Context, bucketID, domainID string) error {
	path := bucketPath(bucketID) + "/domains/" + url.PathEscape(domainID)
	if err := c.do(ctx, http.MethodDelete, path, nil, nil, replaySafe()); err != nil {
		return fmt.Errorf("deleting domain %s on bucket %s: %w", domainID, bucketID, err)
	}
	return nil
}
