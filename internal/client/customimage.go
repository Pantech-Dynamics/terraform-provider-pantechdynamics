package client

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
)

// Custom image statuses reported in Image.Status.
const (
	ImageCreating  = "creating"
	ImageAvailable = "available"
	ImageFailed    = "failed"
	ImageDeleting  = "deleting"
)

// Problem codes the custom image endpoints return.
const (
	// CodeImageNotFound is the 404 for a custom image that is not in the
	// organization, or is deleted.
	CodeImageNotFound = "IMAGE_NOT_FOUND"
	// CodeCustomImagesNotEnabled means custom images are not enabled for
	// the organization yet.
	CodeCustomImagesNotEnabled = "CUSTOM_IMAGES_NOT_ENABLED"
	// CodeImageStillCreating refuses deleting an image that is still being made.
	CodeImageStillCreating = "IMAGE_STILL_CREATING"
)

// ImageSource names what a custom image is made from: exactly one of a
// stopped instance or a snapshot of an instance's main disk.
type ImageSource struct {
	InstanceID string `json:"instance_id,omitempty"`
	SnapshotID string `json:"snapshot_id,omitempty"`
}

// CreateImageRequest makes a custom image.
type CreateImageRequest struct {
	Name        string      `json:"name"`
	Description string      `json:"description,omitempty"`
	Source      ImageSource `json:"source"`
}

// UpdateImageRequest renames a custom image or changes its description. A
// nil field is left as it is.
type UpdateImageRequest struct {
	Name        *string `json:"name,omitempty"`
	Description *string `json:"description,omitempty"`
}

// ListImagesByVisibility returns "public" (catalogue), "private" (the
// organization's custom images) or "all" images.
func (c *Client) ListImagesByVisibility(ctx context.Context, visibility string) ([]Image, error) {
	images, err := listAll[Image](ctx, c, "/images?visibility="+url.QueryEscape(visibility))
	if err != nil {
		return nil, fmt.Errorf("listing %s images: %w", visibility, err)
	}
	return images, nil
}

// CreateImage starts making a custom image. Its id is the returned
// ResourceID. A retry with the same Idempotency-Key returns the original
// operation, so the call is replay-safe.
func (c *Client) CreateImage(ctx context.Context, req CreateImageRequest) (*OperationReference, error) {
	var ref OperationReference
	if err := c.do(ctx, http.MethodPost, "/images", req, &ref, replaySafe()); err != nil {
		return nil, fmt.Errorf("creating image: %w", err)
	}
	return &ref, nil
}

// GetImage returns one image (a custom one, or a catalogue one by id), or
// ErrNotFound.
func (c *Client) GetImage(ctx context.Context, id string) (*Image, error) {
	var img Image
	if err := c.do(ctx, http.MethodGet, imagePath(id), nil, &img); err != nil {
		return nil, fmt.Errorf("getting image %s: %w", id, err)
	}
	return &img, nil
}

// UpdateImage renames a custom image or changes its description.
func (c *Client) UpdateImage(ctx context.Context, id string, req UpdateImageRequest) (*Image, error) {
	var img Image
	if err := c.do(ctx, http.MethodPatch, imagePath(id), req, &img, replaySafe()); err != nil {
		return nil, fmt.Errorf("updating image %s: %w", id, err)
	}
	return &img, nil
}

// DeleteImage starts deleting a custom image. Instances launched from it
// keep running.
func (c *Client) DeleteImage(ctx context.Context, id string) (*OperationReference, error) {
	var ref OperationReference
	if err := c.do(ctx, http.MethodDelete, imagePath(id), nil, &ref, replaySafe()); err != nil {
		return nil, fmt.Errorf("deleting image %s: %w", id, err)
	}
	return &ref, nil
}

func imagePath(id string) string { return "/images/" + url.PathEscape(id) }
