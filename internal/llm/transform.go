package llm

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Allowed temperatures for providers that require snapping.
// Only 0, 0.6, or 1 is allowed for these models.
var allowedTemperatures = [3]float64{0.0, 0.6, 1.0}

// thinkTagRe strips think blocks. Supports both <think>...</think> and the
// legacy "thinking...done" form (case-insensitive, dot-matches-newline).
var thinkTagRe = regexp.MustCompile(`(?is)(?:<think>.*?</think>|thinking.*?done)`)

// legacyThinkTagRe handles the legacy MiniMax bare-delimiter form
// "userquestionac ... done/完成". Kept for compatibility with MiniMax responses;
// the delimiter spelling is a MiniMax-specific quirk and is intentionally
// preserved. Non-greedy matching stops at the first terminator.
var legacyThinkTagRe = regexp.MustCompile(`(?is)userquestionac.*?(?:done|完成)`)

// TransformRequestBody transforms the request body for upstream:
// - Resolves model name via resolver (if downstreamModel provided)
// - Strips fields when requested via opts (e.g. "n")
// - Normalizes reasoning field: promotes "reasoning" to "reasoning_content" when absent
// - Injects a space " " as reasoning_content for assistant messages lacking it (required by some providers)
// - Snaps temperature to allowed values when requested via opts
//
// Optional behavior (temperature snapping, "n" stripping) is controlled by opts.
func TransformRequestBody(body string, downstreamModel string, resolve func(string) string, opts ...TransformOptions) (string, error) {
	if body == "" {
		return body, nil
	}
	val, err := unmarshalMap(body)
	if err != nil {
		return body, err
	}
	transformValue(val, downstreamModel, resolve, opts...)
	out, err := json.Marshal(val)
	if err != nil {
		return body, err
	}
	return string(out), nil
}

// TransformValue is the in-place version for already-parsed bodies (hot path).
// It mutates the provided map in place.
func TransformValue(val map[string]any, downstreamModel string, resolve func(string) string, opts ...TransformOptions) {
	transformValue(val, downstreamModel, resolve, opts...)
}

func transformValue(val map[string]any, downstreamModel string, resolve func(string) string, opts ...TransformOptions) {
	// Inject/overwrite resolved model
	if downstreamModel != "" && resolve != nil {
		val["model"] = resolve(downstreamModel)
	}
	// Strip "n" only when explicitly requested via opts.
	if stripNRequested(opts...) {
		delete(val, "n")
	}
	// Snap temperature only when explicitly requested via opts.
	snapTemperature(val, opts...)
	// Normalize messages: reasoning -> reasoning_content, inject default for assistant
	if messages, ok := val["messages"].([]any); ok {
		for _, msg := range messages {
			msgMap, ok := msg.(map[string]any)
			if !ok {
				continue
			}
			// Normalize: promote "reasoning" to "reasoning_content" when absent
			if r, hasReasoning := msgMap["reasoning"]; hasReasoning {
				if _, hasReasoningContent := msgMap["reasoning_content"]; !hasReasoningContent {
					msgMap["reasoning_content"] = r
				}
				delete(msgMap, "reasoning")
			}
			// Only assistant messages need reasoning_content injected
			if role, _ := msgMap["role"].(string); role != "assistant" {
				continue
			}
			if _, hasReasoningContent := msgMap["reasoning_content"]; hasReasoningContent {
				continue
			}
			// Inject a space as reasoning_content (some providers require it)
			msgMap["reasoning_content"] = " "
		}
	}
}

// TransformOptions carries optional provider-specific transform settings.
type TransformOptions struct {
	SnapTemperature       bool
	StripN                bool
	DisableThinkStripping bool
}

type transformOpts struct {
	snap         bool
	stripN       bool
	disableThink bool
}

// parseTransformOpts unifies option parsing for opts ...any.
// parseTransformOpts merges options; later options override earlier ones (last wins).
func parseTransformOpts(opts ...TransformOptions) transformOpts {
	var res transformOpts
	for _, o := range opts {
		if o.SnapTemperature {
			res.snap = true
		}
		if o.StripN {
			res.stripN = true
		}
		if o.DisableThinkStripping {
			res.disableThink = true
		}
	}
	return res
}

func snapRequested(opts ...TransformOptions) bool {
	return parseTransformOpts(opts...).snap
}

func stripNRequested(opts ...TransformOptions) bool {
	return parseTransformOpts(opts...).stripN
}

func thinkStrippingDisabled(opts ...TransformOptions) bool {
	return parseTransformOpts(opts...).disableThink
}

// PostProcessResponse transforms upstream response for downstream:
// - Overrides model with downstream-facing model ID
// - Renames "reasoning_content" -> "reasoning"
// - Sanitizes response (removes internal fields)
func PostProcessResponse(body string, downstreamModel string, opts ...TransformOptions) (string, error) {
	if body == "" {
		return body, nil
	}
	return sanitizeResponse(body, downstreamModel, opts...)
}

// snapTemperature snaps temperature to allowed values (0, 0.6, 1.0).
// It only applies when explicitly requested via opts.
// On ties, the lower allowed value is chosen (e.g. 0.3 -> 0.0).
func snapTemperature(val map[string]any, opts ...TransformOptions) {
	if !snapRequested(opts...) {
		return
	}
	temp, ok := toFloat64(val["temperature"])
	if !ok {
		return
	}
	if math.IsNaN(temp) || math.IsInf(temp, 0) {
		return
	}
	// Already allowed? (epsilon comparison for float precision)
	for _, a := range allowedTemperatures {
		if math.Abs(temp-a) < 1e-9 {
			return
		}
	}
	// Find nearest (ties keep the first/lower allowed value).
	nearest := allowedTemperatures[0]
	minDiff := math.Abs(temp - nearest)
	for _, a := range allowedTemperatures[1:] {
		d := math.Abs(temp - a)
		if d < minDiff {
			minDiff = d
			nearest = a
		}
	}
	val["temperature"] = nearest
}

func toFloat64(v any) (float64, bool) {
	switch t := v.(type) {
	case float64:
		return t, true
	case json.Number:
		f, err := t.Float64()
		if err != nil {
			return 0, false
		}
		return f, true
	case int:
		return float64(t), true
	case int8:
		return float64(t), true
	case int16:
		return float64(t), true
	case int32:
		return float64(t), true
	case int64:
		return float64(t), true
	case float32:
		return float64(t), true
	case uint:
		return float64(t), true
	case uint8:
		return float64(t), true
	case uint16:
		return float64(t), true
	case uint32:
		return float64(t), true
	case uint64:
		return float64(t), true
	case uintptr:
		return float64(t), true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(t), 64)
		if err != nil {
			return 0, false
		}
		return f, true
	}
	return 0, false
}

// overrideModel replaces the "model" field in the parsed JSON.
func overrideModel(jsonStr, newModel string) (string, error) {
	val, err := unmarshalMap(jsonStr)
	if err != nil {
		return jsonStr, err
	}
	if _, ok := val["model"]; ok {
		val["model"] = newModel
	}
	out, err := json.Marshal(val)
	if err != nil {
		return jsonStr, err
	}
	return string(out), nil
}

// renameReasoningContent renames "reasoning_content" -> "reasoning" in parsed JSON
// (keys only, never inside string content).
func renameReasoningContent(jsonStr string) (string, error) {
	val, err := unmarshalMap(jsonStr)
	if err != nil {
		return jsonStr, err
	}
	renameKeys(val)
	out, err := json.Marshal(val)
	if err != nil {
		return jsonStr, err
	}
	return string(out), nil
}

// sanitizeResponse removes internal upstream fields from response
func sanitizeResponse(jsonStr string, downstreamModel string, opts ...TransformOptions) (string, error) {
	val, err := unmarshalMap(jsonStr)
	if err != nil {
		return jsonStr, err
	}

	if downstreamModel != "" {
		if _, ok := val["model"]; ok {
			val["model"] = downstreamModel
		}
	}

	// Remove root-level internal fields
	internalFields := []string{
		"cost",
		"input_sensitive",
		"output_sensitive",
		"input_sensitive_type",
		"output_sensitive_type",
		"output_sensitive_int",
		"base_resp",
	}
	for _, f := range internalFields {
		delete(val, f)
	}

	// Per-message cleanup
	if choices, ok := val["choices"].([]any); ok {
		for _, choice := range choices {
			choiceMap, ok := choice.(map[string]any)
			if !ok {
				continue
			}
			if msg, ok := choiceMap["message"].(map[string]any); ok {
				// Rename reasoning_content -> reasoning (scoped to message).
				renameKeys(msg)
				// Preserve "name" for function/tool calling responses.
				if _, hasToolCalls := msg["tool_calls"]; !hasToolCalls {
					if _, hasFuncCall := msg["function_call"]; !hasFuncCall {
						delete(msg, "name")
					}
				}
				delete(msg, "audio_content")
				// Strip think tags from content (MiniMax quirk), unless disabled via opts.
				if !thinkStrippingDisabled(opts...) {
					if content, ok := msg["content"].(string); ok {
						if stripped, changed := stripThinkTags(content); changed {
							msg["content"] = stripped
						}
					}
				}
			}
		}
	}

	out, err := json.Marshal(val)
	if err != nil {
		return jsonStr, err
	}
	return string(out), nil
}

// renameKeys renames "reasoning_content" -> "reasoning" throughout v.
func renameKeys(v any) {
	// Scope renaming to message objects only, to avoid corrupting unrelated fields.
	m, ok := v.(map[string]any)
	if !ok {
		return
	}
	// If v itself is a message-like object, rename in place.
	if rc, ok := m["reasoning_content"]; ok {
		if _, has := m["reasoning"]; !has {
			m["reasoning"] = rc
		}
		delete(m, "reasoning_content")
	}
	if choices, ok := m["choices"].([]any); ok {
		for _, c := range choices {
			cm, ok := c.(map[string]any)
			if !ok {
				continue
			}
			msg, ok := cm["message"].(map[string]any)
			if !ok {
				continue
			}
			if rc, ok := msg["reasoning_content"]; ok {
				if _, has := msg["reasoning"]; !has {
					msg["reasoning"] = rc
				}
				delete(msg, "reasoning_content")
			}
		}
	}
}

func unmarshalMap(s string) (map[string]any, error) {
	var val map[string]any
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	if err := dec.Decode(&val); err != nil {
		return nil, err
	}
	if val == nil {
		return nil, errors.New("null JSON object")
	}
	// Reject trailing data.
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, errors.New("trailing JSON data")
		}
		return nil, err
	}
	return val, nil
}

// stripThinkTags removes think-tagged segments from content.
// Returns the stripped content and whether any change was made.
func stripThinkTags(s string) (string, bool) {
	changed := false
	// Legacy MiniMax bare-delimiter handling first, so its inner "thinking"
	// text is not consumed by the primary pattern.
	if legacyThinkTagRe.MatchString(s) {
		s = legacyThinkTagRe.ReplaceAllString(s, "")
		changed = true
	}

	// Remove <think>...</think> / thinking...done segments (case-insensitive).
	if thinkTagRe.MatchString(s) {
		s = thinkTagRe.ReplaceAllString(s, "")
		changed = true
	}

	if !changed {
		return s, false
	}
	s = strings.TrimSpace(s)
	return s, true
}
