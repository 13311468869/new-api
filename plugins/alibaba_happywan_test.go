package plugins_test

import (
	"fmt"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// HappyWan is a distinct contract from wan3.0: smart duration defaults to -1
// with a 45-second ceiling, prompt_extend/shot_type/seed are absent,
// reference_task_type drives task selection, and reference media allows
// 50 images, 10 videos and 10 audios.
func TestAlibabaHappyWanVideo(t *testing.T) {
	plugin := newAlibabaPlugin(t)

	submitCtx := func(model, upstream string, body map[string]any) map[string]any {
		return map[string]any{"model": model, "upstreamModel": upstream, "baseUrl": "https://dashscope.aliyuncs.com", "apiKey": "k", "requestBody": body}
	}
	build := func(t *testing.T, upstream string, body map[string]any) (map[string]any, string) {
		model, _ := body["model"].(string)
		value, err := plugin.Engine.Call(t.Context(), "buildSubmitRequest", submitCtx(model, upstream, body))
		require.NoError(t, err)
		encoded, err := common.Marshal(value)
		require.NoError(t, err)
		var decoded map[string]any
		require.NoError(t, common.Unmarshal(encoded, &decoded))
		return decoded, decoded["url"].(string)
	}
	parameters := func(body map[string]any) map[string]any { return body["body"].(map[string]any)["parameters"].(map[string]any) }
	input := func(body map[string]any) map[string]any { return body["body"].(map[string]any)["input"].(map[string]any) }
	referenceImages := func(count int) []any {
		media := make([]any, 0, count)
		for i := 0; i < count; i++ {
			media = append(media, map[string]any{"type": "reference_image", "url": fmt.Sprintf("https://cdn.example/%d.png", i)})
		}
		return media
	}

	t.Run("text to video reserves smart duration and drops undocumented parameters", func(t *testing.T) {
		body, url := build(t, "happywan", map[string]any{
			"model": "happywan", "prompt": "a cat", "seed": 7, "prompt_extend": true, "shot_type": "multi",
		})
		assert.Equal(t, "https://dashscope.aliyuncs.com/api/v1/services/aigc/video-generation/video-synthesis", url)
		assert.Equal(t, map[string]any{
			"resolution": "1080P", "ratio": "adaptive", "duration": float64(-1), "reference_task_type": "auto",
		}, parameters(body))
		assert.Equal(t, map[string]any{"prompt": "a cat"}, input(body))

		// size is an OpenAI-style compatibility input: it maps onto resolution
		// and ratio locally and is never sent upstream.
		sized, _ := build(t, "happywan", map[string]any{"model": "happywan", "prompt": "a cat", "size": "1280*720"})
		assert.Equal(t, "720P", parameters(sized)["resolution"])
		assert.Equal(t, "16:9", parameters(sized)["ratio"])
		assert.NotContains(t, parameters(sized), "size")
	})

	t.Run("first frame becomes media and the 45-second ceiling holds", func(t *testing.T) {
		body, _ := build(t, "happywan-prime", map[string]any{
			"model": "happywan-prime", "prompt": "p", "image": "https://cdn.example/first.png", "resolution": "720P", "duration": 45,
		})
		assert.Equal(t, []any{map[string]any{"type": "first_frame", "url": "https://cdn.example/first.png"}}, input(body)["media"])
		assert.Equal(t, float64(45), parameters(body)["duration"])
		assert.NotContains(t, input(body), "img_url")

		_, err := plugin.Engine.Call(t.Context(), "buildSubmitRequest", submitCtx("happywan", "happywan", map[string]any{"model": "happywan", "prompt": "p", "duration": 46}))
		require.ErrorContains(t, err, "between 2 and 45")
	})

	t.Run("reference media counts 50 images and rejects mixing with frames", func(t *testing.T) {
		body, _ := build(t, "happywan", map[string]any{
			"model": "happywan", "prompt": "图1 跳舞", "media": referenceImages(50), "reference_task_type": "reference",
		})
		assert.Len(t, input(body)["media"], 50)
		assert.Equal(t, "reference", parameters(body)["reference_task_type"])

		_, err := plugin.Engine.Call(t.Context(), "buildSubmitRequest", submitCtx("happywan", "happywan", map[string]any{
			"model": "happywan", "prompt": "p", "media": referenceImages(51),
		}))
		require.ErrorContains(t, err, "too many input.media entries for reference_image")

		_, err = plugin.Engine.Call(t.Context(), "buildSubmitRequest", submitCtx("happywan", "happywan", map[string]any{
			"model": "happywan", "prompt": "p",
			"media": []any{map[string]any{"type": "first_frame", "url": "https://cdn.example/f.png"}, map[string]any{"type": "reference_image", "url": "https://cdn.example/r.png"}},
		}))
		require.ErrorContains(t, err, "does not allow first_frame/last_frame together with reference media")
	})

	t.Run("edit pins smart duration and adapt ratio while extend takes videos only", func(t *testing.T) {
		body, _ := build(t, "happywan", map[string]any{
			"model": "happywan", "prompt": "clay style", "media": []any{map[string]any{"type": "reference_video", "url": "https://cdn.example/v.mp4"}}, "reference_task_type": "edit",
		})
		assert.Equal(t, map[string]any{
			"resolution": "1080P", "ratio": "adaptive", "duration": float64(-1), "reference_task_type": "edit",
		}, parameters(body))

		_, err := plugin.Engine.Call(t.Context(), "buildSubmitRequest", submitCtx("happywan", "happywan", map[string]any{
			"model": "happywan", "prompt": "p", "media": []any{map[string]any{"type": "reference_video", "url": "https://cdn.example/v.mp4"}}, "reference_task_type": "edit", "duration": 5,
		}))
		require.ErrorContains(t, err, "requires duration -1")

		_, err = plugin.Engine.Call(t.Context(), "buildSubmitRequest", submitCtx("happywan", "happywan", map[string]any{
			"model": "happywan", "prompt": "p",
			"media": []any{map[string]any{"type": "reference_video", "url": "https://cdn.example/v.mp4"}, map[string]any{"type": "reference_image", "url": "https://cdn.example/r.png"}},
			"reference_task_type": "extend",
		}))
		require.ErrorContains(t, err, "reference_video media only")

		_, err = plugin.Engine.Call(t.Context(), "buildSubmitRequest", submitCtx("happywan", "happywan", map[string]any{"model": "happywan", "prompt": "p", "reference_task_type": "rewrite"}))
		require.ErrorContains(t, err, "reference_task_type must be one of")
	})

	t.Run("usage reserves both sides and settles per model shape", func(t *testing.T) {
		factsOf := func(t *testing.T, payload map[string]any) map[string]any {
			value, err := plugin.Engine.Call(t.Context(), "extractUsage", payload)
			require.NoError(t, err)
			encoded, err := common.Marshal(value)
			require.NoError(t, err)
			var facts map[string]any
			require.NoError(t, common.Unmarshal(encoded, &facts))
			return facts
		}

		// Standard model: also splits, since reference-video seconds are billed.
		assert.Equal(t, map[string]any{
			"resolution": "1080P", "input_seconds": float64(0), "output_seconds": float64(45),
		}, factsOf(t, map[string]any{
			"model": "happywan", "upstreamModel": "happywan", "usagePurpose": "billing",
			"requestBody": map[string]any{"model": "happywan", "prompt": "p"},
		}))

		assert.Equal(t, map[string]any{
			"resolution": "1080P", "input_seconds": float64(45), "output_seconds": float64(45),
		}, factsOf(t, map[string]any{
			"model": "happywan", "upstreamModel": "happywan", "usagePurpose": "billing",
			"requestBody": map[string]any{"model": "happywan", "prompt": "p", "media": []any{map[string]any{"type": "reference_video", "url": "https://cdn.example/v.mp4"}}},
		}))

		// Prime: input and output facts, no seconds fact.
		assert.Equal(t, map[string]any{
			"resolution": "720P", "input_seconds": float64(0), "output_seconds": float64(5),
		}, factsOf(t, map[string]any{
			"model": "happywan-prime", "upstreamModel": "happywan-prime", "usagePurpose": "billing",
			"requestBody": map[string]any{"model": "happywan-prime", "prompt": "p", "duration": 5, "resolution": "720P"},
		}))

		assert.Equal(t, map[string]any{
			"resolution": "1080P", "input_seconds": float64(45), "output_seconds": float64(45),
		}, factsOf(t, map[string]any{
			"model": "happywan-prime", "upstreamModel": "happywan-prime", "usagePurpose": "billing",
			"requestBody": map[string]any{"model": "happywan-prime", "prompt": "p", "media": []any{map[string]any{"type": "reference_video", "url": "https://cdn.example/v.mp4"}}},
		}))

		settle := func(t *testing.T, upstream string, usage map[string]any) map[string]any {
			value, err := plugin.Engine.Call(t.Context(), "extractUsageOnComplete", map[string]any{"upstreamModel": upstream}, map[string]any{}, map[string]any{
				"output": map[string]any{"task_status": "SUCCEEDED", "video_url": "https://upstream.example/v.mp4"},
				"usage":  usage,
			})
			require.NoError(t, err)
			encoded, err := common.Marshal(value)
			require.NoError(t, err)
			var facts map[string]any
			require.NoError(t, common.Unmarshal(encoded, &facts))
			return facts
		}

		assert.Equal(t, map[string]any{
			"resolution": "720P", "input_seconds": 4.25, "output_seconds": 6.5,
		}, settle(t, "happywan-prime", map[string]any{"video_count": 1, "duration": 10.75, "input_video_duration": 4.25, "output_video_duration": 6.5, "SR": 720}))

		// The vendor may omit one side; duration is documented as input + output,
		// so the missing side is derived rather than billed at the other rate.
		assert.Equal(t, map[string]any{
			"resolution": "1080P", "input_seconds": 4.25, "output_seconds": 6.5,
		}, settle(t, "happywan-prime", map[string]any{"video_count": 1, "duration": 10.75, "output_video_duration": 6.5, "SR": 1080}))

		assert.Equal(t, map[string]any{"resolution": "480P", "input_seconds": float64(4), "output_seconds": float64(5)},
			settle(t, "happywan", map[string]any{"video_count": 1, "duration": 9, "input_video_duration": 4, "SR": 480}))

		assert.Equal(t, map[string]any{"resolution": "1080P", "input_seconds": float64(0), "output_seconds": float64(5)},
			settle(t, "happywan", map[string]any{"video_count": 1, "duration": 5, "SR": 1080}))

		// wan3.0 keeps its expression variables untouched.
		assert.Equal(t, map[string]any{"seconds": float64(8), "resolution": "720P"}, settle(t, "wan3.0-video", map[string]any{"video_count": 1, "duration": 8, "input_video_duration": 3, "output_video_duration": 5, "SR": 720}))
	})

	t.Run("wan3.0 keeps its own defaults and ceiling", func(t *testing.T) {
		body, _ := build(t, "wan3.0-video", map[string]any{"model": "wan3.0-video", "prompt": "a cat"})
		assert.Equal(t, map[string]any{"resolution": "1080P", "ratio": "adaptive", "duration": float64(5), "prompt_extend": true}, parameters(body))

		_, err := plugin.Engine.Call(t.Context(), "buildSubmitRequest", submitCtx("wan3.0-video", "wan3.0-video", map[string]any{"model": "wan3.0-video", "prompt": "a cat", "duration": 31}))
		require.ErrorContains(t, err, "between 2 and 30")
	})
}
