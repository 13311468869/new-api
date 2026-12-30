package plugins_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	builtinplugins "github.com/QuantumNous/new-api/plugins"
	"github.com/QuantumNous/new-api/relay/channel"
	taskplugin "github.com/QuantumNous/new-api/relay/channel/task/jsplugin"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	sdjModel = "sdj-2.5"
	sdjBase  = "https://api.mai-token.com"
)

func newSDJPlugin(t *testing.T) *jsplugin.LoadedPlugin {
	t.Helper()
	source, err := builtinplugins.Source("sdj")
	require.NoError(t, err)
	plugin, err := jsplugin.NewRegistry().RegisterFactory(source, jsplugin.Options{Key: "sdj"})
	require.NoError(t, err)
	return plugin
}

func decodeSDJNative(t *testing.T, plugin *jsplugin.LoadedPlugin, request map[string]any) (map[string]any, map[string]any, error) {
	t.Helper()
	value, err := plugin.Engine.CallPath(t.Context(), "protocols", []string{"openai_video", "decodeRequest"}, map[string]any{
		"body":          map[string]any{"kind": "json", "value": request},
		"model":         sdjModel,
		"upstreamModel": sdjModel,
	})
	if err != nil {
		return nil, nil, err
	}
	decoded, err := objectValue(value)
	require.NoError(t, err)
	requestBody, ok := decoded["requestBody"].(map[string]any)
	require.True(t, ok)
	return decoded, requestBody, nil
}

func buildSDJSubmit(t *testing.T, plugin *jsplugin.LoadedPlugin, request map[string]any) (map[string]any, map[string]any, string) {
	t.Helper()
	decoded, requestBody, err := decodeSDJNative(t, plugin, request)
	require.NoError(t, err)
	value, err := plugin.Engine.Call(t.Context(), "buildSubmitRequest", map[string]any{
		"requestBody":   requestBody,
		"apiKey":        "sdj-key",
		"baseUrl":       sdjBase,
		"publicTaskId":  "task_public",
		"upstreamModel": sdjModel,
		"model":         sdjModel,
		"action":        decoded["action"],
	})
	require.NoError(t, err)
	submit, err := objectValue(value)
	require.NoError(t, err)
	body, ok := submit["body"].(map[string]any)
	require.True(t, ok)
	headers, ok := submit["headers"].(map[string]any)
	require.True(t, ok)
	return submit, body, headers["Idempotency-Key"].(string)
}

func submitSDJ(t *testing.T, plugin *jsplugin.LoadedPlugin, action string, request map[string]any) (map[string]any, map[string]any, string) {
	t.Helper()
	info := &relaycommon.RelayInfo{
		ChannelMeta:     &relaycommon.ChannelMeta{ChannelBaseUrl: sdjBase, ApiKey: "sdj-key", UpstreamModelName: sdjModel},
		OriginModelName: sdjModel,
		TaskRelayInfo:   &relaycommon.TaskRelayInfo{PublicTaskID: "task_public", Action: action},
	}
	adaptor := taskplugin.New(plugin)
	adaptor.Init(info)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
	c.Set("task_request", request)
	require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))
	reader, err := adaptor.BuildRequestBody(c, info)
	require.NoError(t, err)
	encoded, err := io.ReadAll(reader)
	require.NoError(t, err)
	var body map[string]any
	require.NoError(t, common.Unmarshal(encoded, &body))
	facts, err := adaptor.ExtractUsageFactsValidated(c, info)
	require.NoError(t, err)
	url, err := adaptor.BuildRequestURL(info)
	require.NoError(t, err)
	return body, facts, url
}

func objectValue(value any) (map[string]any, error) {
	if value == nil {
		return nil, nil
	}
	encoded, err := common.Marshal(value)
	if err != nil {
		return nil, err
	}
	var result map[string]any
	if err := common.Unmarshal(encoded, &result); err != nil {
		return nil, err
	}
	return result, nil
}

func TestSDJResponsesProtocol(t *testing.T) {
	testVideoResponsesProtocol(t, videoResponsesTestCase{
		pluginKey: "sdj",
		model:     sdjModel,
		requestBody: map[string]any{
			"model":   sdjModel,
			"input":   "a fox walking through snow",
			"seconds": 8,
			"size":    "1280x720",
		},
		wantAction: "text_to_video",
		wantRequest: map[string]any{
			"model":    sdjModel,
			"prompt":   "a fox walking through snow",
			"duration": float64(8),
			"size":     "1280x720",
		},
		wantUsageKeys:  []string{"billing_seconds", "resolution", "video_input"},
		wantVendorName: "sdj",
	})
}

func TestSDJTextAndFrameRequests(t *testing.T) {
	plugin := newSDJPlugin(t)

	t.Run("text to video uses 720p by default", func(t *testing.T) {
		body, facts, url := submitSDJ(t, plugin, "text_to_video", map[string]any{
			"model": sdjModel, "prompt": "a city at dusk", "duration": float64(5),
		})
		assert.Equal(t, sdjBase+"/v1/videos", url)
		assert.Equal(t, sdjModel, body["model"])
		assert.Equal(t, "720p", body["resolution"])
		assert.Equal(t, float64(5), body["duration"])
		assert.Equal(t, []any{map[string]any{"type": "text", "text": "a city at dusk"}}, body["content"])
		assert.Equal(t, map[string]any{"billing_seconds": float64(5), "resolution": "720p", "video_input": "none"}, facts)
	})

	t.Run("size selects a resolution tier", func(t *testing.T) {
		body, facts, _ := submitSDJ(t, plugin, "image_to_video", map[string]any{
			"model": sdjModel, "prompt": "move", "first_frame": "https://cdn.example/first.png", "size": "1920x1080", "seconds": "6",
		})
		assert.Equal(t, "1080p", body["resolution"])
		assert.Equal(t, float64(6), body["duration"])
		assert.NotContains(t, body, "size")
		content := body["content"].([]any)
		assert.Len(t, content, 2)
		assert.Equal(t, map[string]any{"type": "text", "text": "move"}, content[0])
		assert.Equal(t, map[string]any{"type": "image_url", "role": "first_frame", "image_url": map[string]any{"url": "https://cdn.example/first.png"}}, content[1])
		assert.Equal(t, map[string]any{"billing_seconds": float64(6), "resolution": "1080p", "video_input": "none"}, facts)
	})

	t.Run("first and last frame pair", func(t *testing.T) {
		body, facts, _ := submitSDJ(t, plugin, "image_to_video", map[string]any{
			"model": sdjModel, "first_frame": "https://cdn.example/a.png", "last_frame": "https://cdn.example/b.png", "resolution": "4K", "duration": 5,
		})
		content := body["content"].([]any)
		assert.Len(t, content, 2)
		assert.Equal(t, "4k", body["resolution"])
		assert.Equal(t, map[string]any{"billing_seconds": float64(5), "resolution": "4k", "video_input": "none"}, facts)
	})
}

func TestSDJReferenceAndEditRequests(t *testing.T) {
	plugin := newSDJPlugin(t)

	t.Run("reference video uses the with-reference tier and duration -1 reserves 30", func(t *testing.T) {
		body, facts, _ := submitSDJ(t, plugin, "reference_to_video", map[string]any{
			"model": sdjModel, "prompt": "follow @视频1", "referenceVideos": []any{"https://cdn.example/ref.mp4"}, "resolution": "720p", "duration": -1,
		})
		assert.Equal(t, float64(-1), body["duration"])
		assert.Equal(t, "video", facts["video_input"])
		assert.Equal(t, float64(30), facts["billing_seconds"])
		assert.Equal(t, "720p", facts["resolution"])
	})

	t.Run("edit requires and forwards a reference video", func(t *testing.T) {
		body, facts, _ := submitSDJ(t, plugin, "video_edit", map[string]any{
			"model": sdjModel, "prompt": "replace the coat", "omni_reference_task_type": "edit",
			"referenceVideos": []any{"https://cdn.example/source.mp4"}, "referenceImages": []any{"https://cdn.example/coat.png"}, "resolution": "1080p", "duration": 4,
		})
		assert.Equal(t, "edit", body["omni_reference_task_type"])
		assert.Equal(t, "video", facts["video_input"])
		assert.Equal(t, float64(4), facts["billing_seconds"])
	})

	t.Run("extend uses target resolution and video tier", func(t *testing.T) {
		body, facts, _ := submitSDJ(t, plugin, "video_extension", map[string]any{
			"model": sdjModel, "prompt": "continue", "omni_reference_task_type": "extend",
			"content":    []any{map[string]any{"type": "text", "text": "continue"}, map[string]any{"type": "video_url", "role": "reference_video", "video_url": map[string]any{"url": "https://cdn.example/source.mp4"}}},
			"resolution": "4k", "duration": 7,
		})
		assert.Equal(t, "extend", body["omni_reference_task_type"])
		assert.Equal(t, "4k", facts["resolution"])
		assert.Equal(t, "video", facts["video_input"])
	})
}

func TestSDJRejectsUnsafeOrMalformedRequests(t *testing.T) {
	plugin := newSDJPlugin(t)
	for _, tc := range []struct {
		name    string
		request map[string]any
		want    string
	}{
		{"last frame without first", map[string]any{"prompt": "x", "last_frame": "https://cdn.example/last.png"}, "last_frame requires first_frame"},
		{"edit without video", map[string]any{"prompt": "x", "omni_reference_task_type": "edit"}, "requires a reference video"},
		{"auto duration without video", map[string]any{"prompt": "x", "duration": -1}, "duration -1 requires a reference video"},
		{"too many reference images", map[string]any{"prompt": "x", "referenceImages": make([]any, 31)}, "reference images exceed 30"},
		{"too many reference videos", map[string]any{"prompt": "x", "referenceVideos": make([]any, 11)}, "reference videos exceed 10"},
		{"local image", map[string]any{"prompt": "x", "first_frame": "data:image/png;base64,AAAA"}, "public HTTP/HTTPS URL"},
		{"mixed content and aliases", map[string]any{"content": []any{map[string]any{"type": "text", "text": "x"}}, "first_frame": "https://cdn.example/a.png"}, "do not mix content"},
		{"draft mode", map[string]any{"prompt": "x", "draft": true}, "draft mode is not supported"},
		{"draft upgrade", map[string]any{"prompt": "x", "draft_task_id": "task_draft"}, "draft_task_id is not supported"},
		{"callback", map[string]any{"prompt": "x", "callback_url": "https://example.com/cb"}, "callback_url is not supported"},
	} {
		if tc.name == "too many reference images" {
			for i := range tc.request["referenceImages"].([]any) {
				tc.request["referenceImages"].([]any)[i] = "https://cdn.example/" + string(rune('a'+i)) + ".png"
			}
		}
		if tc.name == "too many reference videos" {
			for i := range tc.request["referenceVideos"].([]any) {
				tc.request["referenceVideos"].([]any)[i] = "https://cdn.example/" + string(rune('a'+i)) + ".mp4"
			}
		}
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := decodeSDJNative(t, plugin, tc.request)
			require.ErrorContains(t, err, tc.want)
		})
	}
}

func TestSDJSubmitRequestHeaderAndState(t *testing.T) {
	plugin := newSDJPlugin(t)
	request := map[string]any{"model": sdjModel, "prompt": "a city", "referenceVideos": []any{"https://cdn.example/ref.mp4"}, "resolution": "1080p", "duration": 4}
	submit, body, key := buildSDJSubmit(t, plugin, request)
	assert.Equal(t, sdjBase+"/v1/videos", submit["url"])
	assert.Equal(t, "task_public", key)
	assert.Equal(t, "Bearer sdj-key", submit["headers"].(map[string]any)["Authorization"])
	assert.Equal(t, "1080p", body["resolution"])
	assert.Equal(t, float64(4), body["duration"])
	assert.Equal(t, "reference_video", (body["content"].([]any)[1].(map[string]any))["role"])

	value, err := plugin.Engine.Call(t.Context(), "parseSubmitResponse",
		map[string]any{"requestBody": body},
		map[string]any{"body": map[string]any{"id": "task_upstream"}},
	)
	require.NoError(t, err)
	parsed, err := objectValue(value)
	require.NoError(t, err)
	assert.Equal(t, "task_upstream", parsed["taskId"])
	assert.Equal(t, map[string]any{"resolution": "1080p", "video_input": "video", "requested_seconds": float64(4)}, parsed["state"])
}

func TestSDJTaskResultAndCompletionSettlement(t *testing.T) {
	plugin := newSDJPlugin(t)
	const expression = `u("resolution") == "480p" && u("video_input") == "none" ? tier("480p·none", u("billing_seconds") * 0.19) : ` +
		`u("resolution") == "480p" && u("video_input") == "video" ? tier("480p·video", u("billing_seconds") * 0.33) : ` +
		`u("resolution") == "720p" && u("video_input") == "none" ? tier("720p·none", u("billing_seconds") * 0.33) : ` +
		`u("resolution") == "720p" && u("video_input") == "video" ? tier("720p·video", u("billing_seconds") * 0.60) : ` +
		`u("resolution") == "1080p" && u("video_input") == "none" ? tier("1080p·none", u("billing_seconds") * 1.20) : ` +
		`u("resolution") == "1080p" && u("video_input") == "video" ? tier("1080p·video", u("billing_seconds") * 1.58) : ` +
		`u("resolution") == "4k" && u("video_input") == "none" ? tier("4k·none", u("billing_seconds") * 2.87) : ` +
		`tier("4k·video", u("billing_seconds") * 3.85)`
	schema, _ := plugin.Meta.UsageForModel(sdjModel)
	require.NoError(t, billing_setting.SmokeTestTaskExpr(expression, schema))

	info := &relaycommon.RelayInfo{
		ChannelMeta:     &relaycommon.ChannelMeta{ChannelBaseUrl: sdjBase, ApiKey: "sdj-key", UpstreamModelName: sdjModel},
		OriginModelName: sdjModel,
		TaskRelayInfo:   &relaycommon.TaskRelayInfo{PublicTaskID: "task_public", Action: "text_to_video"},
	}
	adaptor := taskplugin.New(plugin)
	adaptor.Init(info)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
	c.Set("task_request", map[string]any{"model": sdjModel, "prompt": "a city", "resolution": "720p", "duration": 5})
	require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))
	reserved, err := adaptor.ExtractUsageFactsValidated(c, info)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"billing_seconds": float64(5), "resolution": "720p", "video_input": "none"}, reserved)

	snapshot := &billingexpr.BillingSnapshot{
		BillingMode: billing_setting.BillingModeTieredExpr, ModelName: sdjModel, ExprString: expression, ExprHash: billingexpr.ExprHashString(expression),
		GroupRatio: 1, QuotaPerUnit: 500000, ExprVersion: billingexpr.ExprVersion(expression), TaskUsageBilling: true, UsageFacts: reserved,
	}

	for _, tc := range []struct {
		name         string
		body         string
		wantStatus   string
		wantReason   string
		wantFacts    map[string]any
		wantTier     string
		wantQuota    int
		wantArtifact bool
	}{
		{"still queued", `{"status":"queued","progress":0}`, "QUEUED", "", nil, "", 0, false},
		{"still rendering", `{"status":"in_progress","progress":42}`, "IN_PROGRESS", "", nil, "", 0, false},
		{
			name: "completed settles actual seconds", body: `{"status":"completed","progress":100,"seconds":"4","usage":{"billing_seconds":4,"output_video_duration":4,"seconds":4,"video_count":1},"video_url":"https://cdn.example/v.mp4"}`,
			wantStatus: "SUCCESS", wantFacts: map[string]any{"billing_seconds": float64(4), "resolution": "720p", "video_input": "none"}, wantTier: "720p·none", wantQuota: 660000, wantArtifact: true,
		},
		{"failed refunds", `{"status":"failed","error":{"code":"bad_request","message":"content blocked"}}`, "FAILURE", "content blocked", nil, "", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			task := &model.Task{
				TaskID: "task_public", Action: "text_to_video", Data: []byte(tc.body),
				Properties:  model.Properties{OriginModelName: sdjModel, UpstreamModelName: sdjModel},
				PrivateData: model.TaskPrivateData{UpstreamTaskID: "task_upstream", PluginState: []byte(`{"resolution":"720p","video_input":"none","requested_seconds":5}`)},
			}
			result, err := adaptor.ParseTaskResult(task, &http.Response{StatusCode: http.StatusOK, Header: make(http.Header)}, []byte(tc.body))
			require.NoError(t, err)
			assert.Equal(t, tc.wantStatus, result.Status)
			assert.Equal(t, tc.wantReason, result.Reason)
			if tc.wantStatus != "SUCCESS" {
				return
			}
			assert.Equal(t, tc.wantFacts, result.UsageFacts)
			settled, _, err := service.EvaluateTaskCompletionUsage(snapshot, result.UsageFacts)
			require.NoError(t, err)
			assert.Equal(t, tc.wantTier, settled.MatchedTier)
			assert.Equal(t, tc.wantQuota, settled.ActualQuotaAfterGroup)

			task.Status = model.TaskStatusSuccess
			artifacts, err := adaptor.ListArtifacts(task)
			require.NoError(t, err)
			if tc.wantArtifact {
				assert.Equal(t, []channel.TaskArtifact{{Key: "video", Type: "video", MimeType: "video/mp4"}}, artifacts)
				content, err := adaptor.BuildContentRequest(t.Context(), task, "video", channel.TaskArtifactClientRequest{Method: http.MethodGet})
				require.NoError(t, err)
				assert.Equal(t, sdjBase+"/v1/videos/task_upstream/content", content.URL)
			} else {
				assert.Empty(t, artifacts)
			}
		})
	}
}
