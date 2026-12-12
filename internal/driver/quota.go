package driver

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// Only a provider refusal before any work may move the request to another
// configured login. Never interpret a model's answer or stderr as a signal.
var quotaRefused = errors.New("quota_refused")

func claudeQuota(data []byte) bool {
	var report struct {
		Type   string  `json:"type"`
		Error  bool    `json:"is_error"`
		Status int     `json:"api_error_status"`
		Turns  int     `json:"num_turns"`
		Cost   float64 `json:"total_cost_usd"`
		Result string  `json:"result"`
		Usage  struct {
			Output int `json:"output_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal(data, &report) != nil || report.Type != "result" || !report.Error ||
		report.Turns != 1 || report.Usage.Output != 0 || report.Cost != 0 {
		return false
	}
	return report.Status == 429 || (report.Status == 0 && strings.HasPrefix(report.Result, "You've hit your limit · resets "))
}

func codexQuota(data []byte) bool {
	if !bytes.Contains(data, []byte("turn.failed")) {
		return false
	}
	type failure struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	quota := func(f failure) bool {
		return f.Code == "usage_limit_reached" || (f.Code == "" &&
			(f.Message == "You've hit your usage limit." || strings.HasPrefix(f.Message, "You've hit your usage limit. ")))
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	var thread, started, failed bool
	for {
		var event struct {
			Type     string  `json:"type"`
			ThreadID string  `json:"thread_id"`
			Error    failure `json:"error"`
			failure
		}
		err := dec.Decode(&event)
		if err == io.EOF {
			return failed
		}
		if err != nil || failed {
			return false
		}
		switch event.Type {
		case "thread.started":
			if thread || !threadID.MatchString(event.ThreadID) {
				return false
			}
			thread = true
		case "turn.started":
			if !thread || started {
				return false
			}
			started = true
		case "error":
			if !started || !quota(event.failure) {
				return false
			}
		case "turn.failed":
			if !started || !quota(event.Error) {
				return false
			}
			failed = true
		default:
			return false
		}
	}
}
