package ai

import (
	"context"
	"net/http"
	"net/url"
)

// OpenRouter's Batch API (#40): requests submitted together, answered within
// 24 h (usually minutes) at about half the price. One model per batch.

// Batch states as OpenRouter reports them.
const (
	BatchValidating = "validating"
	BatchInProgress = "in_progress"
	BatchFinalizing = "finalizing"
	BatchCompleted  = "completed"
	BatchFailed     = "failed"
	BatchExpired    = "expired"
	BatchCancelled  = "cancelled"
)

// BatchFinal reports whether a batch state is final.
func BatchFinal(state string) bool {
	return state == BatchCompleted || state == BatchFailed || state == BatchExpired || state == BatchCancelled
}

// BatchRequest is one request of a batch: a chat completion body.
type BatchRequest struct {
	CustomID string      `json:"custom_id"`
	Body     ChatRequest `json:"body"`
}

// BatchInfo is a batch's status.
type BatchInfo struct {
	ID       string `json:"id"`
	Status   string `json:"status"`
	Provider string `json:"provider"`
	Usage    struct {
		Cost float64 `json:"cost"`
	} `json:"usage"`
	// RequestCounts says how many requests are answered so far (#199).
	RequestCounts struct {
		Total     int `json:"total"`
		Completed int `json:"completed"`
		Failed    int `json:"failed"`
	} `json:"request_counts"`
	// ExpiresAt is when OpenRouter gives up on the batch (Unix seconds, 0 if unknown).
	ExpiresAt int64 `json:"expires_at"`
	Errors    any   `json:"errors,omitempty"`
	// Error is why a failed batch failed (e.g. "Reasoning is mandatory for
	// this endpoint and cannot be disabled").
	Error *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// BatchResult is one answer of a finished batch: a chat result, or Err.
type BatchResult struct {
	CustomID string
	Result   ChatResult
	Err      string
}

// CreateBatch submits requests for model as one batch.
func (c *Client) CreateBatch(ctx context.Context, model string, reqs []BatchRequest) (BatchInfo, error) {
	for i := range reqs {
		reqs[i].Body.Model = model
	}
	// OpenRouter wants endpoint and model before the requests: struct order.
	body := struct {
		Endpoint string         `json:"endpoint"`
		Model    string         `json:"model"`
		Requests []BatchRequest `json:"requests"`
	}{"/v1/chat/completions", model, reqs}
	var out BatchInfo
	err := c.do(ctx, http.MethodPost, "/batches", body, &out)
	return out, err
}

// GetBatch reads a batch's status.
func (c *Client) GetBatch(ctx context.Context, id string) (BatchInfo, error) {
	var out BatchInfo
	err := c.do(ctx, http.MethodGet, "/batches/"+url.PathEscape(id), nil, &out)
	return out, err
}

// BatchResults reads every answer of a completed batch (all pages).
func (c *Client) BatchResults(ctx context.Context, id string) ([]BatchResult, error) {
	var out []BatchResult
	cursor := ""
	for {
		q := url.Values{"limit": {"500"}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var page struct {
			Data    []batchRow `json:"data"`
			Results []batchRow `json:"results"`
			HasMore bool       `json:"has_more"`
			Next    string     `json:"next_cursor"`
		}
		if err := c.do(ctx, http.MethodGet, "/batches/"+url.PathEscape(id)+"/results?"+q.Encode(), nil, &page); err != nil {
			return nil, err
		}
		for _, r := range append(page.Data, page.Results...) {
			res := BatchResult{CustomID: r.CustomID}
			switch {
			case r.Error != nil:
				res.Err = r.Error.Message
			case r.Response == nil || r.Response.StatusCode >= 400:
				res.Err = "the request failed"
			default:
				var err error
				if res.Result, err = r.Response.Body.result(""); err != nil {
					res.Err = err.Error()
				}
			}
			out = append(out, res)
		}
		if !page.HasMore || page.Next == "" {
			return out, nil
		}
		cursor = page.Next
	}
}

type batchRow struct {
	CustomID string `json:"custom_id"`
	Response *struct {
		StatusCode int          `json:"status_code"`
		Body       chatResponse `json:"body"`
	} `json:"response"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// Credits is the account's balance (OpenRouter's GET /credits), in USD.
type Credits struct {
	Total float64 `json:"total_credits"`
	Usage float64 `json:"total_usage"`
}

// Credits reads the account's credits.
func (c *Client) Credits(ctx context.Context) (Credits, error) {
	var out struct {
		Data Credits `json:"data"`
	}
	err := c.do(ctx, http.MethodGet, "/credits", nil, &out)
	return out.Data, err
}
