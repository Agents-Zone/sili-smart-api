package service

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	hosttypes "github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// setupTokenStatTestDB 为看板 token 统计测试准备独立内存库，并还原全局看板缓存状态。
func setupTokenStatTestDB(t *testing.T) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	// :memory: 库按连接隔离，结算与断言需共享同一连接
	sqlDB.SetMaxOpenConns(1)

	prevDB, prevLogDB := model.DB, model.LOG_DB
	prevCacheQuotaData, prevDataExport := model.CacheQuotaData, common.DataExportEnabled
	prevRedis, prevBatch := common.RedisEnabled, common.BatchUpdateEnabled
	t.Cleanup(func() {
		model.DB, model.LOG_DB = prevDB, prevLogDB
		model.CacheQuotaDataLock.Lock()
		model.CacheQuotaData = prevCacheQuotaData
		model.CacheQuotaDataLock.Unlock()
		common.DataExportEnabled, common.RedisEnabled, common.BatchUpdateEnabled = prevDataExport, prevRedis, prevBatch
	})
	model.DB, model.LOG_DB = db, db
	common.DataExportEnabled = true
	common.RedisEnabled = false
	common.BatchUpdateEnabled = false

	require.NoError(t, db.AutoMigrate(
		&model.QuotaData{}, &model.User{}, &model.Token{}, &model.Channel{}, &model.Log{},
	))

	model.CacheQuotaDataLock.Lock()
	model.CacheQuotaData = make(map[string]*model.QuotaData)
	model.CacheQuotaDataLock.Unlock()
}

// claudeUpstreamUsage 构造 Claude 适配器产出的 anthropic 语义用量：input_tokens 不含缓存读写。
func claudeUpstreamUsage(inputTokens, cacheRead, cacheCreate5m, cacheCreate1h, outputTokens int) *dto.Usage {
	return &dto.Usage{
		UsageSemantic: "anthropic",
		BillingUsage: dto.NewClaudeMessagesBillingUsage(&dto.ClaudeUsage{
			InputTokens:              inputTokens,
			CacheReadInputTokens:     cacheRead,
			CacheCreationInputTokens: cacheCreate5m + cacheCreate1h,
			OutputTokens:             outputTokens,
			CacheCreation: &dto.ClaudeCacheCreationUsage{
				Ephemeral5mInputTokens: cacheCreate5m,
				Ephemeral1hInputTokens: cacheCreate1h,
			},
		}),
	}
}

// TestPostTextConsumeQuotaTokenStatCountsCacheTokens 固定看板 token 统计口径：
// 实际用量相同（输入 1000 + 输出 100）的请求，无论上游 usage 语义、是否命中或写入提示词缓存，
// quota_data.token_used 都等于全部实际 token，cache_tokens 都等于其中的缓存读写 token；
// 补齐的缓存 token 不得写入日志字段。
func TestPostTextConsumeQuotaTokenStatCountsCacheTokens(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name string
		// 最终请求到上游的格式：用量没有显式语义标记时据此回退判定语义
		relayFormat types.RelayFormat
		channelType int
		usage       *dto.Usage
		// 缓存读写 token 合计，与上游 usage 语义无关
		wantCacheTokens int
		// 日志口径保持现状：anthropic 语义下 prompt_tokens 不含缓存读写 token
		wantLogPromptTokens int
		wantLogCompletion   int
	}{
		{
			name:                "anthropic 未命中缓存",
			relayFormat:         types.RelayFormatClaude,
			channelType:         constant.ChannelTypeAnthropic,
			usage:               claudeUpstreamUsage(1000, 0, 0, 0, 100),
			wantCacheTokens:     0,
			wantLogPromptTokens: 1000,
			wantLogCompletion:   100,
		},
		{
			name:                "anthropic 命中缓存读",
			relayFormat:         types.RelayFormatClaude,
			channelType:         constant.ChannelTypeAnthropic,
			usage:               claudeUpstreamUsage(100, 900, 0, 0, 100),
			wantCacheTokens:     900,
			wantLogPromptTokens: 100,
			wantLogCompletion:   100,
		},
		{
			name:                "anthropic 写入缓存 5m/1h 拆分",
			relayFormat:         types.RelayFormatClaude,
			channelType:         constant.ChannelTypeAnthropic,
			usage:               claudeUpstreamUsage(100, 0, 540, 360, 100),
			wantCacheTokens:     900,
			wantLogPromptTokens: 100,
			wantLogCompletion:   100,
		},
		{
			name:        "openai 语义 prompt 已含缓存",
			relayFormat: types.RelayFormatOpenAI,
			channelType: constant.ChannelTypeOpenAI,
			usage: &dto.Usage{
				PromptTokens:     1000,
				CompletionTokens: 100,
				TotalTokens:      1100,
				PromptTokensDetails: dto.InputTokenDetails{
					CachedTokens: 900,
				},
			},
			wantCacheTokens:     900,
			wantLogPromptTokens: 1000,
			wantLogCompletion:   100,
		},
		{
			name:        "openai 语义 缓存读写计数重叠",
			relayFormat: types.RelayFormatOpenAI,
			channelType: constant.ChannelTypeOpenAI,
			usage: &dto.Usage{
				PromptTokens:     1000,
				CompletionTokens: 100,
				TotalTokens:      1100,
				PromptTokensDetails: dto.InputTokenDetails{
					CachedTokens:     900,
					CacheWriteTokens: 900,
				},
			},
			// 缓存读写合计 1800 超过全部用量，按全部用量封顶，缓存占比不超过 100%
			wantCacheTokens:     1100,
			wantLogPromptTokens: 1000,
			wantLogCompletion:   100,
		},
		{
			name:        "gemini 语义 prompt 已含缓存",
			relayFormat: types.RelayFormatOpenAI,
			channelType: constant.ChannelTypeGemini,
			usage: &dto.Usage{
				BillingUsage: dto.NewGeminiChatBillingUsage(&dto.GeminiUsageMetadata{
					PromptTokenCount:        1000,
					CandidatesTokenCount:    100,
					TotalTokenCount:         1100,
					CachedContentTokenCount: 900,
				}),
			},
			wantCacheTokens:     900,
			wantLogPromptTokens: 1000,
			wantLogCompletion:   100,
		},
		{
			name:        "openrouter claude 计费已从 prompt 拆出缓存",
			relayFormat: types.RelayFormatClaude,
			channelType: constant.ChannelTypeOpenRouter,
			usage: &dto.Usage{
				PromptTokens:     1000,
				CompletionTokens: 100,
				TotalTokens:      1100,
				PromptTokensDetails: dto.InputTokenDetails{
					CachedTokens: 900,
				},
			},
			wantCacheTokens:     900,
			wantLogPromptTokens: 100,
			wantLogCompletion:   100,
		},
	}

	const wantTokenUsed = 1100
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setupTokenStatTestDB(t)

			relayInfo := &relaycommon.RelayInfo{
				RelayFormat:     tt.relayFormat,
				OriginModelName: "claude-sonnet-4-5",
				UserId:          1,
				TokenId:         11,
				UsingGroup:      "default",
				StartTime:       time.Now(),
				// 余额充足，避免触发额度预警通知
				UserQuota: 1 << 40,
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelType: tt.channelType,
					ChannelId:   1,
				},
				PriceData: hosttypes.PriceData{
					ModelRatio:           1,
					CompletionRatio:      1,
					CacheRatio:           0.1,
					CacheCreationRatio:   1.25,
					CacheCreation5mRatio: 1.25,
					CacheCreation1hRatio: 2,
					GroupRatioInfo:       hosttypes.GroupRatioInfo{GroupRatio: 1},
				},
			}
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
			ctx.Set("username", "tester")

			PostTextConsumeQuota(ctx, relayInfo, tt.usage, nil)
			model.SaveQuotaDataCache()

			rows, err := model.GetQuotaDataGroupByToken(0, time.Now().Unix()+3600)
			require.NoError(t, err)
			var gotTokenUsed, gotCacheTokens int
			for _, row := range rows {
				if row.TokenID == relayInfo.TokenId {
					gotTokenUsed += row.TokenUsed
					gotCacheTokens += row.CacheTokens
				}
			}
			assert.Equal(t, wantTokenUsed, gotTokenUsed, "令牌统计 token_used 应等于全部实际 token")
			assert.Equal(t, tt.wantCacheTokens, gotCacheTokens, "令牌统计 cache_tokens 应等于缓存读写 token")

			var logs []model.Log
			require.NoError(t, model.LOG_DB.Where("token_id = ?", relayInfo.TokenId).Find(&logs).Error)
			require.Len(t, logs, 1)
			assert.Equal(t, tt.wantLogPromptTokens, logs[0].PromptTokens, "统计补齐的缓存 token 不应写入日志")
			assert.Equal(t, tt.wantLogCompletion, logs[0].CompletionTokens)
		})
	}
}
