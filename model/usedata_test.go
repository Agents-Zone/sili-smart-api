package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func resetTokenQuotaDataTables(t *testing.T) {
	t.Helper()
	truncateTables(t)
	require.NoError(t, DB.Exec("DELETE FROM quota_data").Error)
	require.NoError(t, DB.Exec("DELETE FROM tokens").Error)
}

func seedTokenQuotaData(t *testing.T, quotaData QuotaData) {
	t.Helper()
	require.NoError(t, DB.Create(&quotaData).Error)
}

// legacyQuotaData 为加 cache_tokens 列之前的看板表结构，只用于构造升级前的历史数据。
type legacyQuotaData struct {
	Id        int
	UserID    int
	Username  string
	ModelName string
	CreatedAt int64
	UseGroup  string
	TokenID   int
	ChannelID int
	NodeName  string
	TokenUsed int
	Count     int
	Quota     int
}

func (legacyQuotaData) TableName() string { return "quota_data" }

func findTokenQuotaDataRow(t *testing.T, rows []*TokenQuotaData, tokenID int, createdAt int64) *TokenQuotaData {
	t.Helper()
	for _, row := range rows {
		if row.TokenID == tokenID && row.CreatedAt == createdAt {
			return row
		}
	}
	t.Fatalf("row (token_id=%d, created_at=%d) not found", tokenID, createdAt)
	return nil
}

func TestGetQuotaDataGroupByTokenAggregatesByTokenAndHour(t *testing.T) {
	resetTokenQuotaDataTables(t)

	seedTokenQuotaData(t, QuotaData{TokenID: 11, CreatedAt: 1000, Count: 2, Quota: 100, TokenUsed: 40})
	seedTokenQuotaData(t, QuotaData{TokenID: 11, CreatedAt: 1100, Count: 1, Quota: 50, TokenUsed: 20})
	seedTokenQuotaData(t, QuotaData{TokenID: 22, CreatedAt: 1200, Count: 3, Quota: 70, TokenUsed: 30})

	rows, err := GetQuotaDataGroupByToken(900, 2000)
	require.NoError(t, err)
	require.Len(t, rows, 3)

	rowAt1000 := findTokenQuotaDataRow(t, rows, 11, 1000)
	assert.Equal(t, 2, rowAt1000.Count)
	assert.Equal(t, 100, rowAt1000.Quota)
	assert.Equal(t, 40, rowAt1000.TokenUsed)

	rowAt1100 := findTokenQuotaDataRow(t, rows, 11, 1100)
	assert.Equal(t, 1, rowAt1100.Count)
	assert.Equal(t, 50, rowAt1100.Quota)
	assert.Equal(t, 20, rowAt1100.TokenUsed)

	token11Rows := 0
	for _, row := range rows {
		if row.TokenID == 11 {
			token11Rows++
		}
	}
	assert.Equal(t, 2, token11Rows)
}

func TestGetQuotaDataGroupByTokenAggregatesSameHourRows(t *testing.T) {
	resetTokenQuotaDataTables(t)

	seedTokenQuotaData(t, QuotaData{TokenID: 11, CreatedAt: 1000, Count: 2, Quota: 100, TokenUsed: 140, CacheTokens: 40})
	seedTokenQuotaData(t, QuotaData{TokenID: 11, CreatedAt: 1000, Count: 1, Quota: 50, TokenUsed: 120, CacheTokens: 20})

	rows, err := GetQuotaDataGroupByToken(900, 2000)
	require.NoError(t, err)
	require.Len(t, rows, 1)

	row := findTokenQuotaDataRow(t, rows, 11, 1000)
	assert.Equal(t, 3, row.Count)
	assert.Equal(t, 150, row.Quota)
	assert.Equal(t, 260, row.TokenUsed)
	assert.Equal(t, 60, row.CacheTokens)
}

func TestGetQuotaDataGroupByTokenFillsTokenNameAndFallsBack(t *testing.T) {
	resetTokenQuotaDataTables(t)

	require.NoError(t, DB.Create(&Token{Id: 11, UserId: 1, Key: "sk-tok-primary", Name: "primary"}).Error)
	require.NoError(t, DB.Create(&Token{Id: 22, UserId: 1, Key: "sk-tok-backup", Name: "backup"}).Error)
	require.NoError(t, DB.Create(&Token{Id: 33, UserId: 1, Key: "sk-tok-empty", Name: ""}).Error)
	require.NoError(t, DB.Delete(&Token{Id: 22}).Error)

	seedTokenQuotaData(t, QuotaData{TokenID: 11, CreatedAt: 1000, Count: 1, Quota: 110, TokenUsed: 10})
	seedTokenQuotaData(t, QuotaData{TokenID: 22, CreatedAt: 1000, Count: 1, Quota: 220, TokenUsed: 20})
	seedTokenQuotaData(t, QuotaData{TokenID: 33, CreatedAt: 1000, Count: 1, Quota: 330, TokenUsed: 30})
	seedTokenQuotaData(t, QuotaData{TokenID: 0, CreatedAt: 1000, Count: 1, Quota: 40, TokenUsed: 40})

	rows, err := GetQuotaDataGroupByToken(900, 2000)
	require.NoError(t, err)
	require.Len(t, rows, 4)

	assert.Equal(t, "primary", findTokenQuotaDataRow(t, rows, 11, 1000).TokenName)
	// 软删除令牌回退为空串，由前端显示 #token_id
	assert.Equal(t, "", findTokenQuotaDataRow(t, rows, 22, 1000).TokenName)
	// 空名称回退为空串
	assert.Equal(t, "", findTokenQuotaDataRow(t, rows, 33, 1000).TokenName)
	// token_id 为 0：名称恒空，聚合数值照常计入
	zeroRow := findTokenQuotaDataRow(t, rows, 0, 1000)
	assert.Equal(t, "", zeroRow.TokenName)
	assert.Equal(t, 40, zeroRow.Quota)
}

func TestGetQuotaDataGroupByTokenFiltersByTimeWindow(t *testing.T) {
	resetTokenQuotaDataTables(t)

	seedTokenQuotaData(t, QuotaData{TokenID: 11, CreatedAt: 999, Count: 1, Quota: 10, TokenUsed: 1})
	seedTokenQuotaData(t, QuotaData{TokenID: 11, CreatedAt: 1000, Count: 1, Quota: 20, TokenUsed: 2})
	seedTokenQuotaData(t, QuotaData{TokenID: 11, CreatedAt: 2001, Count: 1, Quota: 30, TokenUsed: 3})

	rows, err := GetQuotaDataGroupByToken(1000, 2000)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	row := findTokenQuotaDataRow(t, rows, 11, 1000)
	assert.Equal(t, 20, row.Quota)
}

func TestGetQuotaDataGroupByTokenReturnsEmptyWhenNoData(t *testing.T) {
	resetTokenQuotaDataTables(t)

	rows, err := GetQuotaDataGroupByToken(1000, 2000)
	require.NoError(t, err)
	assert.Empty(t, rows)
}

func TestGetQuotaDataGroupByTokenSkipsNameLookupForZeroOnlyAndIncludesEndTime(t *testing.T) {
	resetTokenQuotaDataTables(t)

	seedTokenQuotaData(t, QuotaData{TokenID: 0, CreatedAt: 2000, Count: 1, Quota: 40, TokenUsed: 40})
	seedTokenQuotaData(t, QuotaData{TokenID: 0, CreatedAt: 2001, Count: 1, Quota: 50, TokenUsed: 50})

	rows, err := GetQuotaDataGroupByToken(1000, 2000)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	row := findTokenQuotaDataRow(t, rows, 0, 2000)
	assert.Equal(t, "", row.TokenName)
	assert.Equal(t, 40, row.Quota)
}

// 升级前写入的历史行没有 cache_tokens：加列后必须取默认值 0 而不是 NULL，
// 否则 sum(cache_tokens) 的聚合结果无法扫描成整数。
func TestMigrateQuotaDataDefaultsCacheTokensForHistoricalRows(t *testing.T) {
	resetTokenQuotaDataTables(t)

	// 升级前的表结构与数据：没有 cache_tokens 列。由 GORM 用旧结构建表，
	// 保证建表语句是迁移器可解析的真实格式。
	require.NoError(t, DB.Migrator().DropTable("quota_data"))
	require.NoError(t, DB.AutoMigrate(&legacyQuotaData{}))
	require.NoError(t, DB.Create(&legacyQuotaData{
		UserID: 1, Username: "alice", ModelName: "gpt-a", CreatedAt: 3600,
		UseGroup: "default", TokenID: 11, ChannelID: 1, TokenUsed: 1000, Count: 1, Quota: 500,
	}).Error)

	require.NoError(t, DB.AutoMigrate(&QuotaData{}))

	var nulls int64
	require.NoError(t, DB.Table("quota_data").Where("cache_tokens IS NULL").Count(&nulls).Error)
	assert.EqualValues(t, 0, nulls, "历史行 cache_tokens 应取默认值")

	rows, err := GetQuotaDataGroupByToken(0, 7200)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, 1000, rows[0].TokenUsed)
	assert.Equal(t, 0, rows[0].CacheTokens)
}
