package middleware

import (
	"net/http"
	"strings"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/gin-gonic/gin"
)

// HubTextRequest checks the protocol envelope only. Reject unsupported requests
// before token estimation, media downloads or billing; never filter user text.
func HubTextRequest(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("X-Accel-Buffering", "no")
	if c.ContentType() != "application/json" {
		abortWithOpenAiMessage(c, http.StatusUnsupportedMediaType, "API Hub requires application/json")
		return
	}
	storage, err := common.GetBodyStorage(c)
	if err != nil {
		abortWithOpenAiMessage(c, invalidRequestStatus(err), "cannot read text request")
		return
	}
	data, err := storage.Bytes()
	if err != nil || !ojson.ValidBytes(data) {
		abortWithOpenAiMessage(c, http.StatusBadRequest, "invalid text request")
		return
	}
	responses := c.Request.URL.Path == "/v1/responses"
	body := ojson.ParseBytes(data)
	if !body.IsObject() {
		abortWithOpenAiMessage(c, http.StatusBadRequest, "expected a JSON object")
		return
	}
	valid := true
	seen := make(map[string]bool)
	body.ForEach(func(key, value ojson.Result) bool {
		if seen[key.Str] {
			valid = false
			return false
		}
		seen[key.Str] = true
		switch key.Str {
		case "model":
			valid = value.Type == ojson.String && value.Str != "" && len(value.Str) <= 128 && strings.Trim(value.Str, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._-:/") == ""
		case "messages":
			valid = !responses && hubTextMessages(value)
		case "input":
			valid = responses && (value.Type == ojson.String || hubTextMessages(value))
		case "instructions":
			valid = responses && value.Type == ojson.String
		case "store":
			valid = value.Type == ojson.False
		case "stream":
			valid = value.Type == ojson.True || value.Type == ojson.False
		case "stream_options":
			valid = value.IsObject()
			value.ForEach(func(option, flag ojson.Result) bool {
				valid = option.Str == "include_usage" && (flag.Type == ojson.True || flag.Type == ojson.False)
				return valid
			})
		case "temperature", "top_p":
			valid = value.Type == ojson.Number
		case "max_tokens", "max_completion_tokens":
			valid = !responses
		case "max_output_tokens":
			valid = responses
		default:
			valid = false
		}
		return valid
	})
	if !valid || !seen["model"] || !(seen["messages"] || seen["input"]) {
		abortWithOpenAiMessage(c, http.StatusBadRequest, "API Hub supports stateless text only; omit identifiers, metadata, tools and attachments and do not enable storage")
	}
}

func hubTextMessages(messages ojson.Result) bool {
	if !messages.IsArray() {
		return false
	}
	valid := false
	messages.ForEach(func(_, message ojson.Result) bool {
		valid = message.IsObject()
		var role, content bool
		message.ForEach(func(key, value ojson.Result) bool {
			switch key.Str {
			case "role":
				valid = !role && (value.Str == "system" || value.Str == "developer" || value.Str == "user" || value.Str == "assistant")
				role = true
			case "content":
				valid = !content && value.Type == ojson.String
				content = true
			default:
				valid = false
			}
			return valid
		})
		valid = valid && role && content
		return valid
	})
	return valid
}

// HubTextChannelAllowed applies to the first selection and to every retry.
// Overrides could inject arbitrary client headers or enable upstream storage.
func HubTextChannelAllowed(c *gin.Context) bool {
	settings, ok := common.GetContextKeyType[dto.ChannelSettings](c, constant.ContextKeyChannelSetting)
	return ok && common.GetContextKeyInt(c, constant.ContextKeyChannelType) == constant.ChannelTypeOpenAI &&
		!model_setting.GetGlobalSettings().PassThroughRequestEnabled && !settings.PassThroughBodyEnabled &&
		settings.SystemPrompt == "" && len(settings.RequestPlugins) == 0 &&
		len(common.GetContextKeyStringMap(c, constant.ContextKeyChannelHeaderOverride)) == 0 &&
		len(common.GetContextKeyStringMap(c, constant.ContextKeyChannelParamOverride)) == 0
}
