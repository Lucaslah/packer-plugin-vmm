package postprocessor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"time"

	packersdk "github.com/hashicorp/packer-plugin-sdk/packer"
)

type operation struct {
	ID      string `json:"id"`
	State   string `json:"state"`
	Failure *struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	} `json:"failure"`
}

type accepted struct {
	Operation operation `json:"operation"`
	Resource  struct {
		ID string `json:"id"`
	} `json:"resource"`
}

type problem struct {
	Error  string `json:"error"`
	Detail string `json:"detail"`
}

type uploadClient struct {
	config *Config
	http   *http.Client
}

func (c *uploadClient) upload(ctx context.Context, ui packersdk.Ui, file string, name string) (string, error) {
	image, err := os.Open(file)
	if err != nil {
		return "", err
	}
	defer image.Close()
	info, err := image.Stat()
	if err != nil {
		return "", err
	}

	ui.Say(fmt.Sprintf("Uploading %s to %s as %s", file, c.config.UploadURL, name))
	body := ui.TrackProgress(name, 0, info.Size(), image)
	defer body.Close()
	request, err := c.request(ctx, http.MethodPost, "images?name="+url.QueryEscape(name), body)
	if err != nil {
		return "", err
	}
	request.ContentLength = info.Size()
	request.Header.Set("Content-Type", "application/octet-stream")
	request.Header.Set("Expect", "100-continue")

	var result accepted
	if err := c.send(request, http.StatusAccepted, &result); err != nil {
		return "", fmt.Errorf("uploading %s: %w", file, err)
	}
	if !*c.config.WaitForImport {
		return result.Resource.ID, nil
	}

	ui.Say(fmt.Sprintf("Waiting for VMM to import image %s", result.Resource.ID))
	if err := c.wait(ctx, result.Operation); err != nil {
		return "", fmt.Errorf("importing image %s: %w", result.Resource.ID, err)
	}
	return result.Resource.ID, nil
}

func (c *uploadClient) wait(ctx context.Context, current operation) error {
	ctx, cancel := context.WithTimeout(ctx, c.config.ImportTimeout)
	defer cancel()
	ticker := time.NewTicker(c.config.PollInterval)
	defer ticker.Stop()
	for {
		switch current.State {
		case "Succeeded":
			return nil
		case "Failed", "Cancelled":
			if current.Failure != nil {
				return fmt.Errorf("operation %s %s: %s: %s", current.ID, current.State, current.Failure.Error, current.Failure.Message)
			}
			return fmt.Errorf("operation %s %s", current.ID, current.State)
		}
		select {
		case <-ctx.Done():
			return stillWaiting(ctx, current)
		case <-ticker.C:
		}
		request, err := c.request(ctx, http.MethodGet, "operations/"+url.PathEscape(current.ID), nil)
		if err != nil {
			return err
		}
		if err := c.send(request, http.StatusOK, &current); err != nil {
			if ctx.Err() != nil {
				return stillWaiting(ctx, current)
			}
			return err
		}
	}
}

func stillWaiting(ctx context.Context, current operation) error {
	return fmt.Errorf("operation %s is still %s: %w", current.ID, current.State, ctx.Err())
}

func (c *uploadClient) request(ctx context.Context, method string, resource string, body io.Reader) (*http.Request, error) {
	target, err := url.Parse(c.config.UploadURL)
	if err != nil {
		return nil, err
	}
	relative, err := url.Parse(resource)
	if err != nil {
		return nil, err
	}
	target.Path = path.Join("/", target.Path, "api/v1", relative.Path)
	target.RawQuery = relative.RawQuery
	request, err := http.NewRequestWithContext(ctx, method, target.String(), body)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+c.config.UploadToken)
	request.Header.Set("Accept", "application/json")
	return request, nil
}

func (c *uploadClient) send(request *http.Request, expected int, result any) error {
	response, err := c.http.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	content, err := io.ReadAll(response.Body)
	if err != nil {
		return err
	}
	if response.StatusCode != expected {
		var details problem
		if json.Unmarshal(content, &details) == nil && details.Error != "" {
			return fmt.Errorf("%s (%d %s): %s", request.URL.Path, response.StatusCode, details.Error, details.Detail)
		}
		return fmt.Errorf("%s: unexpected status %s: %s", request.URL.Path, response.Status, bytes.TrimSpace(content))
	}
	if err := json.Unmarshal(content, result); err != nil {
		return errors.Join(fmt.Errorf("%s: invalid response", request.URL.Path), err)
	}
	return nil
}
