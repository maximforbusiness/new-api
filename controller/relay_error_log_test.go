package controller

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel/openai"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestProcessChannelErrorUsesSnapshotWithoutLeakingChannelMetadata(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousRedisEnabled := common.RedisEnabled
	previousMainDatabaseType := common.MainDatabaseType()
	previousLogDatabaseType := common.LogDatabaseType()
	previousErrorLogEnabled := constant.ErrorLogEnabled

	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := database.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, database.AutoMigrate(&model.User{}, &model.Log{}))
	model.DB, model.LOG_DB = database, database
	common.RedisEnabled = false
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	constant.ErrorLogEnabled = true
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.RedisEnabled = previousRedisEnabled
		common.SetDatabaseTypes(previousMainDatabaseType, previousLogDatabaseType)
		constant.ErrorLogEnabled = previousErrorLogEnabled
		require.NoError(t, sqlDB.Close())
	})

	require.NoError(t, database.Create(&model.User{Id: 7, Username: "log-owner", Group: "default"}).Error)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	ctx.Set("id", 7)
	ctx.Set("username", "log-owner")
	ctx.Set("token_name", "test-token")
	ctx.Set("token_id", 11)
	ctx.Set("original_model", "gpt-test")
	ctx.Set("group", "default")
	ctx.Set("channel_id", 202)
	ctx.Set("channel_name", "mutable-context-channel")
	ctx.Set("channel_type", 9)
	ctx.Set("use_channel", []string{"101"})
	common.SetContextKey(ctx, constant.ContextKeyRequestStartTime, time.Now().Add(-time.Second))

	channelSnapshot := types.ChannelError{
		ChannelId:   101,
		ChannelType: 1,
		ChannelName: "snapshot-channel",
		AutoBan:     false,
	}
	apiErr := types.NewOpenAIError(errors.New("upstream failed"), types.ErrorCodeBadResponseStatusCode, http.StatusBadGateway)

	processChannelError(ctx, channelSnapshot, apiErr, nil)

	var stored model.Log
	require.NoError(t, database.First(&stored).Error)
	assert.Equal(t, channelSnapshot.ChannelId, stored.ChannelId)
	storedOther, err := common.StrToMap(stored.Other)
	require.NoError(t, err)
	assert.Equal(t, float64(http.StatusBadGateway), storedOther["status_code"])
	for _, key := range []string{"channel_id", "channel_name", "channel_type"} {
		assert.NotContains(t, storedOther, key)
	}
	adminInfo, ok := storedOther["admin_info"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, []any{"101"}, adminInfo["use_channel"])

	logs, total, err := model.GetUserLogs(7, model.LogFilter{Type: model.LogTypeError}, 0, 10)
	require.NoError(t, err)
	require.Equal(t, int64(1), total)
	require.Len(t, logs, 1)
	assert.Equal(t, channelSnapshot.ChannelId, logs[0].ChannelId)
	assert.Empty(t, logs[0].ChannelName)
	userOther, err := common.StrToMap(logs[0].Other)
	require.NoError(t, err)
	assert.NotContains(t, userOther, "admin_info")
	for _, key := range []string{"channel_id", "channel_name", "channel_type"} {
		assert.NotContains(t, userOther, key)
	}
}

func TestHubRelayPrivacyDoesNotLogOrRewritePayloads(t *testing.T) {
	previousPrivacy, previousCache := common.HubRelayPrivacy, common.GetDiskCacheConfig()
	previousTimeout := constant.StreamingTimeout
	common.HubRelayPrivacy, constant.StreamingTimeout = true, 30
	cachePath := t.TempDir()
	common.SetDiskCacheConfig(common.DiskCacheConfig{Enabled: true, ThresholdMB: 0, MaxSizeMB: 10, Path: cachePath})
	var output bytes.Buffer
	common.LogWriterMu.Lock()
	previousOutput, previousErrors := gin.DefaultWriter, gin.DefaultErrorWriter
	gin.DefaultWriter, gin.DefaultErrorWriter = &output, &output
	common.LogWriterMu.Unlock()
	t.Cleanup(func() {
		common.LogWriterMu.Lock()
		gin.DefaultWriter, gin.DefaultErrorWriter = previousOutput, previousErrors
		common.LogWriterMu.Unlock()
		common.HubRelayPrivacy, constant.StreamingTimeout = previousPrivacy, previousTimeout
		common.SetDiskCacheConfig(previousCache)
	})

	const marker = "synthetic-content-3084"
	const payload = `{"messages":[{"role":"user","content":"` + marker + `"}]}`
	router := gin.New()
	router.Use(middleware.PanicRecover(), middleware.RequestId())
	middleware.SetUpLogger(router)
	router.Use(middleware.BodyStorageCleanup())
	router.POST("/v1/chat/completions", func(c *gin.Context) {
		assert.Equal(t, marker, c.Query("context"))
		storage, err := common.GetBodyStorage(c)
		require.NoError(t, err)
		assert.False(t, storage.IsDisk())
		data, err := io.ReadAll(common.NewReplayableBodyReader(storage))
		require.NoError(t, err)
		assert.Equal(t, payload, string(data))
		body, closer, err := relaycommon.NewOutboundJSONBody(data)
		require.NoError(t, err)
		defer closer.Close()
		replayed, err := io.ReadAll(body)
		require.NoError(t, err)
		assert.Equal(t, payload, string(replayed))
		_, err = common.WriteDiskCacheFile(common.DiskCacheTypeBody, data)
		require.Error(t, err)
		assert.NoDirExists(t, common.GetDiskCacheDir())
		// The malformed last frame used to be printed even outside debug mode.
		stream := `data: {"choices":[],"usage":{"prompt_tokens":7,"completion_tokens":3,"total_tokens":10}}` + "\n\ndata: " + marker + "\n\ndata: [DONE]\n\n"
		info := &relaycommon.RelayInfo{IsStream: true, DisablePing: true, ChannelMeta: &relaycommon.ChannelMeta{}, RelayMode: relayconstant.RelayModeChatCompletions, RelayFormat: types.RelayFormatOpenAI}
		usage, failure := openai.OaiStreamHandler(c, info, &http.Response{Body: io.NopCloser(strings.NewReader(stream))})
		require.Nil(t, failure)
		require.NotNil(t, usage)
		assert.Equal(t, 10, usage.TotalTokens)
		assert.Equal(t, "no-store", c.Writer.Header().Get("Cache-Control"))
	})
	router.POST("/error", func(c *gin.Context) {
		reply := &http.Response{StatusCode: 502, Body: io.NopCloser(strings.NewReader(marker))}
		failure := service.RelayErrorHandler(c.Request.Context(), reply, false)
		require.NotNil(t, failure)
		c.Status(failure.StatusCode)
	})
	router.POST("/panic", func(c *gin.Context) { panic(marker) })
	for _, tc := range []struct {
		path   string
		status int
	}{
		{"/v1/chat/completions", 200}, {"/error", 502}, {"/panic", 500},
	} {
		request := httptest.NewRequest(http.MethodPost, tc.path+"?context="+marker, strings.NewReader(payload))
		request.Header.Set("X-Context", marker)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, request)
		require.Equal(t, tc.status, w.Code)
		if tc.status == http.StatusOK {
			assert.Contains(t, w.Body.String(), marker)
		}
		assert.NotEmpty(t, w.Header().Get(common.RequestIdKey))
		assert.Contains(t, output.String(), w.Header().Get(common.RequestIdKey))
	}
	assert.NotContains(t, output.String(), marker)
}

func TestHubRelayPrivacyRejectsNonTextBeforeDistribution(t *testing.T) {
	previous := common.HubRelayPrivacy
	common.HubRelayPrivacy = true
	t.Cleanup(func() { common.HubRelayPrivacy = previous })
	router := gin.New()
	router.Use(middleware.BodyStorageCleanup(), middleware.HubTextRequest)
	for _, path := range []string{"/v1/chat/completions", "/v1/responses"} {
		router.POST(path, func(c *gin.Context) {
			storage, err := common.GetBodyStorage(c)
			require.NoError(t, err)
			data, err := storage.Bytes()
			require.NoError(t, err)
			c.Data(http.StatusOK, "application/json", data)
		})
	}
	const chat = `"model":"fixture-model","messages":[{"role":"user","content":"synthetic-echo-143"}]`
	const input = `"model":"fixture-model","input":"synthetic-echo-143"`
	for _, tc := range []struct {
		path, fields string
		status       int
	}{
		{"chat/completions", chat + `,"temperature":0,"stream":true,"stream_options":{"include_usage":true}`, 200},
		{"responses", input + `,"store":false`, 200},
		{"responses", `"model":"m","input":[{"role":"user","content":"synthetic-echo-143"}]`, 200},
		{"responses", input + `,"store":true`, 400},
		{"responses", input + `,"store":true,"store":false`, 400},
		{"responses", input + `,"previous_response_id":"synthetic-echo-143"`, 400},
		{"responses", input + `,"background":true`, 400},
		{"responses", input + `,"tools":[{"type":"web_search"}]`, 400},
		{"chat/completions", chat + `,"user":"synthetic-echo-143"`, 400},
		{"chat/completions", chat + `,"metadata":{"value":"synthetic-echo-143"}`, 400},
		{"chat/completions", chat + `,"safety_identifier":"synthetic-echo-143"`, 400},
		{"chat/completions", chat + `,"prompt_cache_key":"synthetic-echo-143"`, 400},
		{"chat/completions", chat + `,"extra_body":{"store":true}`, 400},
		{"chat/completions", `"model":"m","messages":[{"role":"user","content":[{"type":"image_url","url":"synthetic-echo-143"}]}]`, 400},
	} {
		body := "{" + tc.fields + "}"
		req := httptest.NewRequest(http.MethodPost, "/v1/"+tc.path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		require.Equal(t, tc.status, w.Code, tc.fields)
		assert.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		if tc.status == http.StatusOK {
			assert.Equal(t, body, w.Body.String())
		} else {
			assert.NotContains(t, w.Body.String(), "synthetic-echo-143")
		}
	}
}
