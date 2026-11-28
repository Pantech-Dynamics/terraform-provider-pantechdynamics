package client

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"testing"
)

const bucketJSON = `{"id":"bkt_1","name":"uploads","region":"af-abj","endpoint":"https://s3.af-abj.pantechdynamics.com","quota_bytes":0,"size_bytes":4096,"object_count":12,"versioning":false,"object_lock":false,"encryption":"sse_s3","public_prefixes":[],"state":"active","created_at":"2026-11-20T09:00:00Z"}`

func TestGetBucket(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		wantErr func(error) bool
	}{
		{"found", 200, bucketJSON, nil},
		{"not found", 404, `{"status":404,"code":"BUCKET_NOT_FOUND"}`, func(e error) bool { return errors.Is(e, ErrNotFound) }},
		{"not in the beta", 403, `{"status":403,"code":"OBJECT_STORAGE_NOT_ENABLED"}`, func(e error) bool {
			return HasCode(e, CodeObjectStorageNotEnabled) && !errors.Is(e, ErrNotFound)
		}},
		{"unauthenticated", 401, `{"status":401,"code":"UNAUTHENTICATED"}`, func(e error) bool { return HasCode(e, "UNAUTHENTICATED") }},
		{"malformed json", 200, `{"id":`, func(e error) bool { return e != nil }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/v1/buckets/bkt_1" {
					t.Errorf("got %s %s", r.Method, r.URL.Path)
				}
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			})
			b, err := c.GetBucket(context.Background(), "bkt_1")
			if tt.wantErr != nil {
				if err == nil || !tt.wantErr(err) {
					t.Fatalf("err = %v", err)
				}
				return
			}
			if err != nil || b.Name != "uploads" || b.State != BucketActive || b.CreatedAt == nil || b.SizeBytes != 4096 || b.ObjectCount != 12 {
				t.Fatalf("bucket = %+v, err = %v", b, err)
			}
		})
	}
}

func TestCreateBucketSendsTheBodyAndAKey(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var got map[string]any
		_ = json.Unmarshal(body, &got)
		if r.Method != http.MethodPost || r.URL.Path != "/v1/buckets" || r.Header.Get("Idempotency-Key") == "" ||
			got["name"] != "uploads" || got["quota_bytes"] != float64(1<<30) || got["versioning"] != true || got["region"] != nil {
			t.Errorf("got %s %s %s", r.Method, r.URL.Path, body)
		}
		w.WriteHeader(201)
		_, _ = w.Write([]byte(bucketJSON[:len(bucketJSON)-1] + `,"operation_id":"op_1"}`))
	})
	b, err := c.CreateBucket(context.Background(), CreateBucketRequest{Name: "uploads", QuotaBytes: 1 << 30, Versioning: true})
	if err != nil || b.OperationID == nil || *b.OperationID != "op_1" {
		t.Fatalf("bucket = %+v, err = %v", b, err)
	}
}

func TestDeleteBucketForce(t *testing.T) {
	for _, force := range []bool{false, true} {
		c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			want := ""
			if force {
				want = "force=true"
			}
			if r.Method != http.MethodDelete || r.URL.Path != "/v1/buckets/bkt_1" || r.URL.RawQuery != want {
				t.Errorf("got %s %s?%s", r.Method, r.URL.Path, r.URL.RawQuery)
			}
			w.WriteHeader(202)
			_, _ = w.Write([]byte(`{"operation_id":"op_2","resource_id":"bkt_1","status":"submitted"}`))
		})
		if err := c.DeleteBucket(context.Background(), "bkt_1", force); err != nil {
			t.Fatal(err)
		}
	}
}

func TestObjectStorageKeys(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/object-storage/keys":
			w.WriteHeader(201)
			_, _ = w.Write([]byte(`{"id":"osk_1","name":"app","region":"af-abj","access_key_id":"AK1","read_only":true,"buckets":["uploads"],"created_at":"2026-11-20T09:00:00Z","secret_access_key":"s3cr3t","endpoint":"https://s3.af-abj.pantechdynamics.com"}`))
		case "GET /v1/object-storage/keys":
			_, _ = w.Write([]byte(`{"data":[{"id":"osk_1","name":"app","region":"af-abj","access_key_id":"AK1","read_only":true,"buckets":["uploads"],"created_at":"2026-11-20T09:00:00Z"}]}`))
		case "DELETE /v1/object-storage/keys/osk_1":
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"status":404,"code":"OBJECT_STORAGE_KEY_NOT_FOUND"}`))
		default:
			t.Errorf("got %s %s", r.Method, r.URL.Path)
		}
	})
	ctx := context.Background()
	k, err := c.CreateObjectStorageKey(ctx, CreateObjectStorageKeyRequest{Name: "app", ReadOnly: true, Buckets: []string{"uploads"}})
	if err != nil || k.SecretAccessKey != "s3cr3t" || k.AccessKeyID != "AK1" {
		t.Fatalf("key = %+v, err = %v", k, err)
	}
	keys, err := c.ListObjectStorageKeys(ctx)
	if err != nil || len(keys) != 1 || !keys[0].ReadOnly {
		t.Fatalf("keys = %+v, err = %v", keys, err)
	}
	if err := c.DeleteObjectStorageKey(ctx, "osk_1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestObjectStorageStatusAndBucketRules(t *testing.T) {
	ctx := context.Background()

	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/object-storage":
			_, _ = w.Write([]byte(`{"enabled":true,"endpoint":"https://s3.af-abj.pantechdynamics.com","beta":true,"direct_upload_enabled":true,"block_public_access":true,"limits":{"max_buckets":20,"max_storage_bytes":1099511627776,"max_objects":100000}}`))
		case "GET /v1/buckets/bkt_1/stats":
			_, _ = w.Write([]byte(`{"size_bytes":8192,"object_count":4}`))
		case "GET /v1/buckets/bkt_1/cors":
			_, _ = w.Write([]byte(`{"rules":[{"id":"web","allowed_origins":["https://app.example.com"],"allowed_methods":["GET","PUT"],"allowed_headers":["*"],"expose_headers":["ETag"],"max_age_seconds":3600}]}`))
		case "PUT /v1/buckets/bkt_1/cors":
			if r.Header.Get("Idempotency-Key") == "" {
				t.Error("missing Idempotency-Key on PUT cors")
			}
			body, _ := io.ReadAll(r.Body)
			_, _ = w.Write(body)
		case "GET /v1/buckets/bkt_1/lifecycle":
			_, _ = w.Write([]byte(`{"rules":[{"id":"logs","prefix":"logs/","enabled":true,"expiration_days":30,"noncurrent_expiration_days":7,"abort_incomplete_multipart_days":3,"expired_object_delete_marker":false}]}`))
		case "PUT /v1/buckets/bkt_1/lifecycle":
			if r.Header.Get("Idempotency-Key") == "" {
				t.Error("missing Idempotency-Key on PUT lifecycle")
			}
			body, _ := io.ReadAll(r.Body)
			_, _ = w.Write(body)
		case "GET /v1/buckets/bkt_1/tags":
			_, _ = w.Write([]byte(`{"tags":[{"key":"env","value":"prod"}]}`))
		case "PUT /v1/buckets/bkt_1/tags":
			if r.Header.Get("Idempotency-Key") == "" {
				t.Error("missing Idempotency-Key on PUT tags")
			}
			body, _ := io.ReadAll(r.Body)
			_, _ = w.Write(body)
		case "GET /v1/buckets/bkt_1/object-lock":
			_, _ = w.Write([]byte(`{"enabled":true,"mode":"GOVERNANCE","days":30,"years":0}`))
		case "PUT /v1/buckets/bkt_1/object-lock":
			if r.Header.Get("Idempotency-Key") == "" {
				t.Error("missing Idempotency-Key on PUT object-lock")
			}
			body, _ := io.ReadAll(r.Body)
			_, _ = w.Write(body)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})

	st, err := c.GetObjectStorageStatus(ctx)
	if err != nil || !st.Enabled || !st.DirectUploadEnabled || st.BlockPublicAccess == nil || !*st.BlockPublicAccess || st.Limits == nil || st.Limits.MaxBuckets != 20 {
		t.Fatalf("status = %+v, err = %v", st, err)
	}

	stats, err := c.GetBucketStats(ctx, "bkt_1")
	if err != nil || stats.SizeBytes != 8192 || stats.ObjectCount != 4 {
		t.Fatalf("stats = %+v, err = %v", stats, err)
	}

	corsRules, err := c.GetBucketCORS(ctx, "bkt_1")
	if err != nil || len(corsRules) != 1 || corsRules[0].ID != "web" || corsRules[0].MaxAgeSeconds != 3600 {
		t.Fatalf("cors = %+v, err = %v", corsRules, err)
	}
	putCORS, err := c.PutBucketCORS(ctx, "bkt_1", []BucketCORSRule{{ID: "r1", AllowedOrigins: []string{"*"}, AllowedMethods: []string{"GET"}}})
	if err != nil || len(putCORS) != 1 || putCORS[0].AllowedHeaders == nil || putCORS[0].ExposeHeaders == nil {
		t.Fatalf("putCORS = %+v, err = %v", putCORS, err)
	}

	lcRules, err := c.GetBucketLifecycle(ctx, "bkt_1")
	if err != nil || len(lcRules) != 1 || lcRules[0].ID != "logs" || lcRules[0].ExpirationDays != 30 {
		t.Fatalf("lifecycle = %+v, err = %v", lcRules, err)
	}
	putLC, err := c.PutBucketLifecycle(ctx, "bkt_1", nil)
	if err != nil || putLC == nil || len(putLC) != 0 {
		t.Fatalf("putLC = %+v, err = %v", putLC, err)
	}

	tags, err := c.GetBucketTags(ctx, "bkt_1")
	if err != nil || len(tags) != 1 || tags[0].Key != "env" || tags[0].Value != "prod" {
		t.Fatalf("tags = %+v, err = %v", tags, err)
	}
	putTags, err := c.PutBucketTags(ctx, "bkt_1", []BucketTag{{Key: "team", Value: "platform"}})
	if err != nil || len(putTags) != 1 || putTags[0].Key != "team" {
		t.Fatalf("putTags = %+v, err = %v", putTags, err)
	}

	ol, err := c.GetBucketObjectLock(ctx, "bkt_1")
	if err != nil || !ol.Enabled || ol.Mode != ObjectLockModeGovernance || ol.Days != 30 {
		t.Fatalf("object-lock = %+v, err = %v", ol, err)
	}
	putOL, err := c.PutBucketObjectLock(ctx, "bkt_1", BucketObjectLock{Enabled: true, Mode: ObjectLockModeCompliance, Years: 1})
	if err != nil || !putOL.Enabled || putOL.Mode != ObjectLockModeCompliance || putOL.Years != 1 {
		t.Fatalf("putOL = %+v, err = %v", putOL, err)
	}
}

func TestObjectStorageSettingsAndEncryption(t *testing.T) {
	ctx := context.Background()
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var got map[string]any
		if len(body) > 0 {
			_ = json.Unmarshal(body, &got)
		}
		switch r.Method + " " + r.URL.Path {
		case "PATCH /v1/object-storage/settings":
			if r.Header.Get("Idempotency-Key") == "" || got["block_public_access"] != true {
				t.Errorf("settings PATCH got %s", body)
			}
			_, _ = w.Write([]byte(`{"block_public_access":true}`))
		case "PATCH /v1/buckets/bkt_1":
			if got["encryption"] != BucketEncryptionSSES3 {
				t.Errorf("bucket PATCH got %s", body)
			}
			_, _ = w.Write([]byte(bucketJSON))
		case "POST /v1/object-storage/keys":
			if got["permissions"] != ObjectStoragePermWriteOnly || got["expires_at"] != "2027-01-01T00:00:00Z" {
				t.Errorf("key POST got %s", body)
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"osk_2","name":"uploader","region":"af-abj","access_key_id":"AK2","read_only":false,"permissions":"write_only","buckets":["uploads"],"prefixes":["incoming/"],"expires_at":"2027-01-01T00:00:00Z","created_at":"2026-11-28T09:00:00Z","secret_access_key":"sec","endpoint":"https://s3.af-abj.pantechdynamics.com"}`))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})

	settings, err := c.UpdateObjectStorageSettings(ctx, true)
	if err != nil || !settings.BlockPublicAccess {
		t.Fatalf("settings = %+v, err = %v", settings, err)
	}
	enc := BucketEncryptionSSES3
	b, err := c.UpdateBucket(ctx, "bkt_1", UpdateBucketRequest{Encryption: &enc})
	if err != nil || b.Encryption != BucketEncryptionSSES3 {
		t.Fatalf("bucket = %+v, err = %v", b, err)
	}
	exp := "2027-01-01T00:00:00Z"
	k, err := c.CreateObjectStorageKey(ctx, CreateObjectStorageKeyRequest{
		Name:        "uploader",
		Permissions: ObjectStoragePermWriteOnly,
		Buckets:     []string{"uploads"},
		Prefixes:    []string{"incoming/"},
		ExpiresAt:   &exp,
	})
	if err != nil || k.Permissions != ObjectStoragePermWriteOnly || len(k.Prefixes) != 1 || k.ExpiresAt == nil || *k.ExpiresAt != exp {
		t.Fatalf("key = %+v, err = %v", k, err)
	}
}

func TestBucketSharesNotificationsAndDomains(t *testing.T) {
	ctx := context.Background()
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/buckets/shared":
			_, _ = w.Write([]byte(`{"data":[{"share_id":"bsh_1","bucket_id":"bkt_9","bucket_name":"partner","region":"af-abj","endpoint":"https://s3.af-abj.pantechdynamics.com","owner_organization_id":"org_owner","permissions":"read_only","prefixes":["reports/"],"expires_at":"2027-06-01T00:00:00Z","created_at":"2026-11-28T10:00:00Z","s3_bucket_ref":"org_owner:partner"}]}`))
		case "POST /v1/buckets/bkt_1/shares":
			if r.Header.Get("Idempotency-Key") == "" {
				t.Error("missing Idempotency-Key on POST shares")
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"bsh_1","bucket_id":"bkt_1","owner_organization_id":"org_a","grantee_organization_id":"org_b","permissions":"read_only","prefixes":["exports/"],"expires_at":"2027-06-01T00:00:00Z","revoked_at":null,"created_at":"2026-11-28T10:00:00Z","updated_at":"2026-11-28T10:00:00Z"}`))
		case "GET /v1/buckets/bkt_1/shares":
			_, _ = w.Write([]byte(`{"data":[{"id":"bsh_1","bucket_id":"bkt_1","owner_organization_id":"org_a","grantee_organization_id":"org_b","permissions":"read_only","prefixes":["exports/"],"expires_at":null,"revoked_at":null,"created_at":"2026-11-28T10:00:00Z","updated_at":"2026-11-28T10:00:00Z"}]}`))
		case "DELETE /v1/buckets/bkt_1/shares/bsh_1":
			w.WriteHeader(http.StatusNoContent)
		case "DELETE /v1/buckets/bkt_1/shares/bsh_missing":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"status":404,"code":"BUCKET_SHARE_NOT_FOUND"}`))
		case "POST /v1/buckets/bkt_1/notifications":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"bnt_1","bucket_id":"bkt_1","name":"uploads-hook","events":["object.created"],"prefix":"uploads/","suffix":".jpg","target_type":"webhook","target_id":"whk_1","enabled":true,"created_at":"2026-11-28T10:00:00Z","updated_at":"2026-11-28T10:00:00Z"}`))
		case "GET /v1/buckets/bkt_1/notifications":
			_, _ = w.Write([]byte(`{"data":[{"id":"bnt_1","bucket_id":"bkt_1","name":"uploads-hook","events":["object.created"],"prefix":"uploads/","suffix":".jpg","target_type":"webhook","target_id":"whk_1","enabled":true,"created_at":"2026-11-28T10:00:00Z","updated_at":"2026-11-28T10:00:00Z"}]}`))
		case "PATCH /v1/buckets/bkt_1/notifications/bnt_1":
			_, _ = w.Write([]byte(`{"id":"bnt_1","bucket_id":"bkt_1","name":"uploads-hook","events":["object.created","object.removed"],"prefix":"","suffix":".png","target_type":"webhook","target_id":"whk_1","enabled":false,"created_at":"2026-11-28T10:00:00Z","updated_at":"2026-11-28T10:05:00Z"}`))
		case "DELETE /v1/buckets/bkt_1/notifications/bnt_missing":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"status":404,"code":"BUCKET_NOTIFICATION_NOT_FOUND"}`))
		case "POST /v1/buckets/bkt_1/domains":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"bdom_1","bucket_id":"bkt_1","hostname":"cdn.example.com","certificate_id":"cert_1","index_document":"index.html","error_document":"404.html","spa_mode":true,"cache_ttl_seconds":3600,"status":"active","created_at":"2026-11-28T10:00:00Z","updated_at":"2026-11-28T10:00:00Z"}`))
		case "GET /v1/buckets/bkt_1/domains":
			_, _ = w.Write([]byte(`{"data":[{"id":"bdom_1","bucket_id":"bkt_1","hostname":"cdn.example.com","certificate_id":"cert_1","index_document":"index.html","error_document":"404.html","spa_mode":true,"cache_ttl_seconds":3600,"status":"active","created_at":"2026-11-28T10:00:00Z","updated_at":"2026-11-28T10:00:00Z"}]}`))
		case "PATCH /v1/buckets/bkt_1/domains/bdom_1":
			_, _ = w.Write([]byte(`{"id":"bdom_1","bucket_id":"bkt_1","hostname":"cdn.example.com","certificate_id":"cert_2","index_document":"home.html","error_document":"","spa_mode":false,"cache_ttl_seconds":60,"status":"active","created_at":"2026-11-28T10:00:00Z","updated_at":"2026-11-28T10:05:00Z"}`))
		case "DELETE /v1/buckets/bkt_1/domains/bdom_missing":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"status":404,"code":"BUCKET_DOMAIN_NOT_FOUND"}`))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})

	shared, err := c.ListSharedBuckets(ctx)
	if err != nil || len(shared) != 1 || shared[0].BucketName != "partner" || shared[0].S3BucketRef != "org_owner:partner" {
		t.Fatalf("shared = %+v, err = %v", shared, err)
	}

	exp := "2027-06-01T00:00:00Z"
	sh, err := c.CreateBucketShare(ctx, "bkt_1", CreateBucketShareRequest{
		GranteeOrganizationID: "org_b",
		Permissions:           ObjectStoragePermReadOnly,
		Prefixes:              []string{"exports/"},
		ExpiresAt:             &exp,
	})
	if err != nil || sh.ID != "bsh_1" || sh.OwnerOrganizationID != "org_a" {
		t.Fatalf("share = %+v, err = %v", sh, err)
	}
	if shares, err := c.ListBucketShares(ctx, "bkt_1"); err != nil || len(shares) != 1 {
		t.Fatalf("shares = %+v, err = %v", shares, err)
	}
	if err := c.RevokeBucketShare(ctx, "bkt_1", "bsh_1"); err != nil {
		t.Fatal(err)
	}
	if err := c.RevokeBucketShare(ctx, "bkt_1", "bsh_missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}

	enabled := true
	nt, err := c.CreateBucketNotification(ctx, "bkt_1", CreateBucketNotificationRequest{
		Name: "uploads-hook", Events: []string{BucketNotificationEventCreated},
		Prefix: "uploads/", Suffix: ".jpg", TargetType: BucketNotificationTargetWebhook, TargetID: "whk_1", Enabled: &enabled,
	})
	if err != nil || nt.ID != "bnt_1" {
		t.Fatalf("notification = %+v, err = %v", nt, err)
	}
	if nts, err := c.ListBucketNotifications(ctx, "bkt_1"); err != nil || len(nts) != 1 {
		t.Fatalf("notifications = %+v, err = %v", nts, err)
	}
	disabled := false
	updatedNT, err := c.UpdateBucketNotification(ctx, "bkt_1", "bnt_1", UpdateBucketNotificationRequest{Enabled: &disabled})
	if err != nil || updatedNT.Enabled {
		t.Fatalf("updated notification = %+v, err = %v", updatedNT, err)
	}
	if err := c.DeleteBucketNotification(ctx, "bkt_1", "bnt_missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}

	idx := "index.html"
	ttl := int64(3600)
	dom, err := c.CreateBucketDomain(ctx, "bkt_1", CreateBucketDomainRequest{
		Hostname: "cdn.example.com", CertificateID: "cert_1", IndexDocument: &idx,
		ErrorDocument: "404.html", SPAMode: true, CacheTTLSeconds: &ttl,
	})
	if err != nil || dom.ID != "bdom_1" || dom.CacheTTLSeconds != 3600 {
		t.Fatalf("domain = %+v, err = %v", dom, err)
	}
	if doms, err := c.ListBucketDomains(ctx, "bkt_1"); err != nil || len(doms) != 1 {
		t.Fatalf("domains = %+v, err = %v", doms, err)
	}
	cert2 := "cert_2"
	updatedDom, err := c.UpdateBucketDomain(ctx, "bkt_1", "bdom_1", UpdateBucketDomainRequest{CertificateID: &cert2})
	if err != nil || updatedDom.CertificateID != "cert_2" {
		t.Fatalf("updated domain = %+v, err = %v", updatedDom, err)
	}
	if err := c.DeleteBucketDomain(ctx, "bkt_1", "bdom_missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}
