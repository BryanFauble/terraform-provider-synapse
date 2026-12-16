package synapse

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
)

// Synapse requires parts of at least 5 MiB, except the last; a small file is
// uploaded as one part.
const uploadPartSize = 5 * 1024 * 1024

type multipartUploadStatus struct {
	UploadID           FlexString `json:"uploadId"`
	State              string     `json:"state"`
	PartsState         string     `json:"partsState"`
	ResultFileHandleID FlexString `json:"resultFileHandleId"`
}

// UploadFile uploads data as a new Synapse file handle with the multipart
// upload API and returns the file handle ID. storageLocationID 0 means the
// Synapse default storage.
func (c *Client) UploadFile(ctx context.Context, fileName, contentType string, data []byte, storageLocationID int64) (string, error) {
	if len(data) > uploadPartSize {
		return "", fmt.Errorf("uploading %s: files larger than %d bytes are not supported", fileName, uploadPartSize)
	}
	sum := md5.Sum(data) // Synapse requires MD5 checksums for uploads.
	md5Hex := hex.EncodeToString(sum[:])

	request := map[string]interface{}{
		"concreteType":    "org.sagebionetworks.repo.model.file.MultipartUploadRequest",
		"contentType":     contentType,
		"contentMD5Hex":   md5Hex,
		"fileName":        fileName,
		"fileSizeBytes":   len(data),
		"generatePreview": false,
		"partSizeBytes":   uploadPartSize,
	}
	if storageLocationID != 0 {
		request["storageLocationId"] = storageLocationID
	}
	var status multipartUploadStatus
	start := reqPath("/file/multipart").withQuery(url.Values{"forceRestart": {"true"}})
	if err := c.doFile(ctx, http.MethodPost, start, request, &status); err != nil {
		return "", fmt.Errorf("starting upload of %s: %w", fileName, err)
	}
	if status.State == "COMPLETED" {
		return status.ResultFileHandleID.String(), nil
	}
	uploadID := status.UploadID.String()
	uploadSegment := asSegment(uploadID)

	var urls struct {
		PartPresignedURLs []struct {
			PartNumber         int               `json:"partNumber"`
			UploadPresignedURL string            `json:"uploadPresignedUrl"`
			SignedHeaders      map[string]string `json:"signedHeaders"`
		} `json:"partPresignedUrls"`
	}
	batch := map[string]interface{}{"uploadId": uploadID, "partNumbers": []int{1}}
	if err := c.doFile(ctx, http.MethodPost, reqPath("/file/multipart/{uploadId}/presigned/url/batch", uploadSegment), batch, &urls); err != nil {
		return "", fmt.Errorf("getting upload URL for %s: %w", fileName, err)
	}
	if len(urls.PartPresignedURLs) != 1 {
		return "", fmt.Errorf("getting upload URL for %s: expected 1 URL, got %d", fileName, len(urls.PartPresignedURLs))
	}
	part := urls.PartPresignedURLs[0]
	if err := c.putPart(ctx, part.UploadPresignedURL, part.SignedHeaders, data); err != nil {
		return "", fmt.Errorf("uploading %s: %w", fileName, err)
	}

	var added struct {
		AddPartState string `json:"addPartState"`
		ErrorMessage string `json:"errorMessage"`
	}
	addPath := reqPath("/file/multipart/{uploadId}/add/{partNumber}", uploadSegment, asSegment(strconv.Itoa(part.PartNumber))).
		withQuery(url.Values{"partMD5Hex": {md5Hex}})
	if err := c.doFile(ctx, http.MethodPut, addPath, nil, &added); err != nil {
		return "", fmt.Errorf("adding part of %s: %w", fileName, err)
	}
	if added.AddPartState != "ADD_SUCCESS" {
		return "", fmt.Errorf("adding part of %s: %s %s", fileName, added.AddPartState, added.ErrorMessage)
	}

	if err := c.doFile(ctx, http.MethodPut, reqPath("/file/multipart/{uploadId}/complete", uploadSegment), nil, &status); err != nil {
		return "", fmt.Errorf("completing upload of %s: %w", fileName, err)
	}
	if status.State != "COMPLETED" {
		return "", fmt.Errorf("completing upload of %s: unexpected state %q", fileName, status.State)
	}
	return status.ResultFileHandleID.String(), nil
}

// putPart sends one part to its presigned storage URL. The URL carries its
// own authorization, so no Synapse token is sent.
func (c *Client) putPart(ctx context.Context, url string, headers map[string]string, data []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, url, bytes.NewReader(data))
	if err != nil {
		return err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	req.ContentLength = int64(len(data))
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("storage responded %d: %s", resp.StatusCode, bytes.TrimSpace(body))
	}
	return nil
}
