/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import assert from 'node:assert/strict'
import { describe, test } from 'node:test'

import dayjs from '@/lib/dayjs'
import { formatChartTime } from '@/lib/time'

import type { TokenQuotaDataItem } from '../../types'
import { processTokenChartData, resolveTokenLabel } from '../charts'
import { buildDayHourPoints } from '../use-topn-time-range'

const t = (k: string) => k
const DAY = 86400

function item(
  tokenId: number,
  tokenName: string,
  createdAt: number,
  tokenUsed?: number,
  cacheTokens?: number
): TokenQuotaDataItem {
  return {
    token_id: tokenId,
    token_name: tokenName,
    created_at: createdAt,
    token_used: tokenUsed,
    cache_tokens: cacheTokens,
  }
}

// 排行柱的一个数据段（缓存或非缓存）；total 与 cacheShare 为所属令牌的
// 全部用量与缓存占比
type RankValue = {
  Token: string
  Kind: string
  value: number
  total: number
  cacheShare: number
}

// 排行柱按缓存/非缓存堆叠后每个令牌两行，按令牌汇总才是柱长（全部用量）
function totalOf(values: RankValue[], token: string): number {
  return values
    .filter((v) => v.Token === token)
    .reduce((sum, v) => sum + v.value, 0)
}

function tokensInOrder(values: RankValue[]): string[] {
  return [...new Set(values.map((v) => v.Token))]
}

describe('resolveTokenLabel', () => {
  test('token_id 0 resolves to the no-token-consumption label', () => {
    assert.equal(
      resolveTokenLabel({ token_id: 0, token_name: '', created_at: 0 }, t),
      'No token consumption'
    )
  })

  test('missing name falls back to #token_id', () => {
    assert.equal(
      resolveTokenLabel({ token_id: 101, token_name: '', created_at: 0 }, t),
      '#101'
    )
  })

  test('non-empty name wins over the fallback', () => {
    assert.equal(
      resolveTokenLabel(
        { token_id: 11, token_name: 'key-prod-01', created_at: 0 },
        t
      ),
      'key-prod-01'
    )
  })
})

describe('processTokenChartData rank', () => {
  // A aggregates to 300K across two time records; B 200K; C 100K.
  const rows: TokenQuotaDataItem[] = [
    item(1, 'A', DAY, 100_000),
    item(1, 'A', DAY * 2, 200_000),
    item(2, 'B', DAY, 200_000),
    item(3, 'C', DAY, 100_000),
  ]

  test('distinct token_ids sharing a name stay separate series', () => {
    const sameName = [
      item(1, 'dup', DAY, 100_000),
      item(2, 'dup', DAY, 50_000),
      item(3, 'other', DAY, 10_000),
    ]
    const { spec_token_rank } = processTokenChartData(sameName, 'day', t)
    const values: RankValue[] = spec_token_rank.data[0].values
    assert.deepEqual(tokensInOrder(values), ['dup', 'dup #2', 'other'])
    assert.equal(totalOf(values, 'dup'), 100_000)
    assert.equal(totalOf(values, 'dup #2'), 50_000)
  })

  test('ranks by aggregated token_used desc and truncates to limit', () => {
    const { spec_token_rank } = processTokenChartData(rows, 'day', t, 2)
    const values: RankValue[] = spec_token_rank.data[0].values
    assert.deepEqual(tokensInOrder(values), ['A', 'B'])
    assert.equal(totalOf(values, 'A'), 300_000)
    assert.equal(totalOf(values, 'B'), 200_000)
  })

  test('rank subtext shows the top-N total in millions', () => {
    const { spec_token_rank } = processTokenChartData(rows, 'day', t, 2)
    assert.equal(spec_token_rank.title.subtext, 'Total: 0.50 M')
  })

  test('subtext prefixes the queried date range when provided', () => {
    const { spec_token_rank, spec_token_trend } = processTokenChartData(
      rows,
      'day',
      t,
      2,
      '2026-10-07 ~ 2026-11-05'
    )
    assert.equal(
      spec_token_rank.title.subtext,
      '2026-10-07 ~ 2026-11-05 · Total: 0.50 M'
    )
    assert.equal(
      spec_token_trend.title.subtext,
      '2026-10-07 ~ 2026-11-05 · Total: 0.50 M'
    )
  })

  test('rankBarCount mirrors the number of ranked bars', () => {
    assert.equal(processTokenChartData(rows, 'day', t, 2).rankBarCount, 2)
    assert.equal(processTokenChartData(rows, 'day', t, 10).rankBarCount, 3)
    assert.equal(processTokenChartData([], 'day', t).rankBarCount, 0)
  })

  test('token_id 0 records count toward ranking with fallback label', () => {
    const zeroRows = [
      item(0, '', 3600 * 5, 50_000),
      item(1, 'A', 3600 * 5, 30_000),
    ]
    const { spec_token_rank } = processTokenChartData(zeroRows, 'day', t)
    const values: RankValue[] = spec_token_rank.data[0].values
    assert.deepEqual(tokensInOrder(values), ['No token consumption', 'A'])
    assert.equal(totalOf(values, 'No token consumption'), 50_000)
  })

  test('missing token_used is treated as zero, never NaN', () => {
    const sparse = [item(1, 'A', DAY), item(2, 'B', DAY, 40_000)]
    const { spec_token_rank } = processTokenChartData(sparse, 'day', t)
    const values: RankValue[] = spec_token_rank.data[0].values
    assert.deepEqual(tokensInOrder(values), ['B', 'A'])
    assert.equal(totalOf(values, 'A'), 0)
    assert.ok(Number.isFinite(values[0].value))
  })
})

describe('processTokenChartData rank cache split', () => {
  // A: 1.92M 用量中 98% 命中缓存；B: 200K 全部非缓存
  const rows: TokenQuotaDataItem[] = [
    item(1, 'A', DAY, 1_920_000, 1_881_600),
    item(2, 'B', DAY, 200_000, 0),
  ]

  test('rank bar stacks non-cached and cached tokens per token', () => {
    const { spec_token_rank } = processTokenChartData(rows, 'day', t)
    const values: RankValue[] = spec_token_rank.data[0].values

    assert.equal(spec_token_rank.stack, true)
    assert.equal(spec_token_rank.seriesField, 'Kind')
    assert.deepEqual(values, [
      {
        Token: 'A',
        Kind: 'Non-cached',
        value: 38_400,
        total: 1_920_000,
        cacheShare: 0.98,
      },
      {
        Token: 'A',
        Kind: 'Cached',
        value: 1_881_600,
        total: 1_920_000,
        cacheShare: 0.98,
      },
      {
        Token: 'B',
        Kind: 'Non-cached',
        value: 200_000,
        total: 200_000,
        cacheShare: 0,
      },
      { Token: 'B', Kind: 'Cached', value: 0, total: 200_000, cacheShare: 0 },
    ])
  })

  test('bar-end label shows the token total with cache share', () => {
    const { spec_token_rank } = processTokenChartData(rows, 'day', t)
    const values: RankValue[] = spec_token_rank.data[0].values
    const label = spec_token_rank.label as {
      formatMethod: (text: string, datum: RankValue) => string
    }

    assert.equal(label.formatMethod('', values[1]), '1.92 M · 98%')
    assert.equal(label.formatMethod('', values[3]), '0.20 M · 0%')
  })

  test('label keeps only the cached segment, which sits at the bar end', () => {
    const { spec_token_rank } = processTokenChartData(rows, 'day', t)
    const values: RankValue[] = spec_token_rank.data[0].values
    const label = spec_token_rank.label as {
      position: string
      dataFilter: (items: { data?: RankValue }[]) => unknown[]
    }

    assert.equal(label.position, 'outside')
    assert.deepEqual(label.dataFilter(values.map((data) => ({ data }))), [
      { data: values[1] },
      { data: values[3] },
    ])
  })

  test('label falls back to every segment when no label item is recognized', () => {
    const { spec_token_rank } = processTokenChartData(rows, 'day', t)
    const label = spec_token_rank.label as {
      dataFilter: (items: unknown[]) => unknown[]
    }
    // 图表库若改变标签项结构（原始数据不再放在 data 上），不应把标签全部滤掉
    const items = [
      { datum: { Kind: 'Cached' } },
      { datum: { Kind: 'Non-cached' } },
    ]

    assert.equal(label.dataFilter(items), items)
  })

  test('legend and colors distinguish the two stack segments', () => {
    const { spec_token_rank } = processTokenChartData(rows, 'day', t)

    assert.equal(spec_token_rank.legends.visible, true)
    assert.deepEqual(spec_token_rank.color.domain, ['Non-cached', 'Cached'])
    assert.equal(spec_token_rank.color.range.length, 2)
  })

  test('legend click cannot hide a stack segment', () => {
    const { spec_token_rank } = processTokenChartData(rows, 'day', t)

    assert.equal(spec_token_rank.legends.filter, false)
  })

  test('value axis leaves headroom so the longest bar keeps its label outside', () => {
    const { spec_token_rank } = processTokenChartData(rows, 'day', t)
    const valueAxis = spec_token_rank.axes[1] as { expand?: { max?: number } }

    assert.ok((valueAxis.expand?.max ?? 0) > 0, '数值轴上限需要留出余量')
  })

  test('cache share is rounded to a whole percent', () => {
    const { spec_token_rank } = processTokenChartData(
      [item(1, 'A', DAY, 300_000, 200_000)],
      'day',
      t
    )
    const values: RankValue[] = spec_token_rank.data[0].values
    const label = spec_token_rank.label as {
      formatMethod: (text: string, datum: RankValue) => string
    }

    assert.equal(label.formatMethod('', values[1]), '0.30 M · 67%')
  })

  test('missing cache_tokens is shown as all non-cached', () => {
    const { spec_token_rank } = processTokenChartData(
      [item(1, 'A', DAY, 500_000)],
      'day',
      t
    )
    const values: RankValue[] = spec_token_rank.data[0].values

    assert.deepEqual(
      values.map((v) => [v.Kind, v.value]),
      [
        ['Non-cached', 500_000],
        ['Cached', 0],
      ]
    )
  })

  test('cache_tokens above token_used is capped at the token total', () => {
    const { spec_token_rank } = processTokenChartData(
      [item(1, 'A', DAY, 500_000, 900_000)],
      'day',
      t
    )
    const values: RankValue[] = spec_token_rank.data[0].values

    assert.deepEqual(
      values.map((v) => [v.Kind, v.value, v.cacheShare]),
      [
        ['Non-cached', 0, 1],
        ['Cached', 500_000, 1],
      ]
    )
  })

  test('cache is aggregated across time records before splitting', () => {
    const { spec_token_rank } = processTokenChartData(
      [
        item(1, 'A', DAY, 100_000, 60_000),
        item(1, 'A', DAY * 2, 200_000, 140_000),
      ],
      'day',
      t
    )
    const values: RankValue[] = spec_token_rank.data[0].values

    assert.deepEqual(
      values.map((v) => [v.Kind, v.value, v.cacheShare]),
      [
        ['Non-cached', 100_000, 2 / 3],
        ['Cached', 200_000, 2 / 3],
      ]
    )
  })

  test('zero-usage token keeps a finite label instead of dividing by zero', () => {
    const { spec_token_rank } = processTokenChartData(
      [item(1, 'A', DAY, 0, 0)],
      'day',
      t
    )
    const values: RankValue[] = spec_token_rank.data[0].values
    const label = spec_token_rank.label as {
      formatMethod: (text: string, datum: RankValue) => string
    }

    assert.equal(values[0].cacheShare, 0)
    assert.equal(label.formatMethod('', values[1]), '0.00 M · 0%')
  })

  test('hover tooltip shows both segments with total and cache share', () => {
    const { spec_token_rank } = processTokenChartData(rows, 'day', t)
    const dimension = spec_token_rank.tooltip.dimension as {
      updateContent: (
        items: { key: string; value: string | number }[]
      ) => { key: string; value: string | number }[]
    }

    const shown = dimension.updateContent([
      { key: 'Non-cached', value: 38_400 },
      { key: 'Cached', value: 1_881_600 },
    ])

    assert.deepEqual(shown, [
      { key: 'Total:', value: '1.92 M' },
      { key: 'Cache share', value: '98%' },
      { key: 'Non-cached', value: '0.04 M' },
      { key: 'Cached', value: '1.88 M' },
    ])
  })

  test('trend keeps total tokens per time bucket when cache split is on', () => {
    const { spec_token_trend } = processTokenChartData(rows, 'day', t)
    const values = spec_token_trend.data[0].values
    const a = values.find(
      (v: { Token: string; Time: string }) => v.Token === 'A'
    )

    assert.ok(a)
    assert.equal(a.value, 1_920_000)
  })
})

describe('processTokenChartData trend', () => {
  test('merges records within the same granularity bucket', () => {
    const rows = [
      item(1, 'A', 3600 * 5, 100_000),
      item(1, 'A', 3600 * 6, 100_000),
    ]
    const { spec_token_trend } = processTokenChartData(rows, 'day', t)
    const values = spec_token_trend.data[0].values
    const dayKey = formatChartTime(3600 * 5, 'day')
    assert.equal(dayKey, formatChartTime(3600 * 6, 'day'))
    const aAtDay = values.find(
      (v: { Token: string; Time: string }) =>
        v.Token === 'A' && v.Time === dayKey
    )
    assert.ok(aAtDay)
    assert.equal(aAtDay.value, 200_000)
  })

  test('pads zero entries for top tokens missing at a time point', () => {
    const t1 = 3600 * 5
    const t2 = 3600 * 5 + DAY
    const rows = [
      item(1, 'A', t1, 100_000),
      item(1, 'A', t2, 100_000),
      item(2, 'B', t1, 0),
    ]
    const { spec_token_trend } = processTokenChartData(rows, 'day', t, 2)
    const values = spec_token_trend.data[0].values
    const times = [...new Set(values.map((v: { Time: string }) => v.Time))]
    assert.equal(times.length, 2)
    for (const time of times) {
      const b = values.find(
        (v: { Token: string; Time: string }) =>
          v.Token === 'B' && v.Time === time
      )
      assert.ok(b, `missing B entry at ${time}`)
      assert.equal(b.value, 0)
    }
  })

  test('only includes top N series in trend values', () => {
    const rows = [item(1, 'A', DAY, 100_000), item(2, 'B', DAY, 50_000)]
    const { spec_token_trend } = processTokenChartData(rows, 'day', t, 1)
    const tokens = [
      ...new Set(
        spec_token_trend.data[0].values.map((v: { Token: string }) => v.Token)
      ),
    ]
    assert.deepEqual(tokens, ['A'])
  })
})

describe('processTokenChartData empty state', () => {
  test('empty data returns empty-state specs', () => {
    const { spec_token_rank, spec_token_trend } = processTokenChartData(
      [],
      'day',
      t
    )
    assert.equal(spec_token_rank.data[0].values.length, 0)
    assert.equal(spec_token_trend.data[0].values.length, 0)
    assert.equal(spec_token_rank.title.subtext, 'No data available')
    assert.equal(spec_token_trend.title.subtext, 'No data available')
    assert.equal(spec_token_rank.type, 'bar')
    assert.equal(spec_token_trend.type, 'area')
  })

  test('empty state keeps the date range prefix', () => {
    const { spec_token_rank, spec_token_trend } = processTokenChartData(
      [],
      'day',
      t,
      10,
      '2026-10-07 ~ 2026-11-05'
    )
    assert.equal(
      spec_token_rank.title.subtext,
      '2026-10-07 ~ 2026-11-05 · No data available'
    )
    assert.equal(
      spec_token_trend.title.subtext,
      '2026-10-07 ~ 2026-11-05 · No data available'
    )
  })
})

describe('processTokenChartData explicit time points', () => {
  const at = (datetime: string) => dayjs(datetime).unix()
  const hourPoints = buildDayHourPoints('2026-11-03')

  test('explicit hour axis pads the day to 24 points with zeros', () => {
    const rows = [item(11, 'A', at('2026-11-03 10:00:00'), 100)]
    const { spec_token_trend } = processTokenChartData(
      rows,
      'hour',
      t,
      2,
      undefined,
      hourPoints
    )
    const values = spec_token_trend.data[0].values
    assert.equal(values.length, 24)
    assert.equal(
      values.find(
        (v: { Token: string; Time: string }) =>
          v.Token === 'A' && v.Time === '11-03 10:00'
      )?.value,
      100
    )
    assert.equal(
      values.find(
        (v: { Token: string; Time: string }) =>
          v.Token === 'A' && v.Time === '11-03 00:00'
      )?.value,
      0
    )
  })

  test('each top series covers all 24 explicit points', () => {
    const rows = [
      item(11, 'A', at('2026-11-03 10:00:00'), 100),
      item(22, 'B', at('2026-11-03 10:00:00'), 50),
    ]
    const { spec_token_trend } = processTokenChartData(
      rows,
      'hour',
      t,
      2,
      undefined,
      hourPoints
    )
    const values = spec_token_trend.data[0].values
    assert.equal(values.length, 48)
    assert.equal(
      values.find(
        (v: { Token: string; Time: string }) =>
          v.Token === 'B' && v.Time === '11-03 10:00'
      )?.value,
      50
    )
  })

  test('data time points outside the explicit list are dropped', () => {
    const rows = [
      item(11, 'A', at('2026-11-03 10:00:00'), 100),
      item(11, 'A', at('2026-11-04 10:00:00'), 70),
    ]
    const { spec_token_trend } = processTokenChartData(
      rows,
      'hour',
      t,
      2,
      undefined,
      hourPoints
    )
    const values = spec_token_trend.data[0].values
    assert.equal(values.length, 24)
    assert.ok(!values.some((v: { Time: string }) => v.Time === '11-04 10:00'))
  })

  test('empty timePoints array falls back to data-derived points', () => {
    const rows = [item(11, 'A', at('2026-11-03 10:00:00'), 100)]
    const { spec_token_trend } = processTokenChartData(
      rows,
      'hour',
      t,
      2,
      undefined,
      []
    )
    assert.equal(spec_token_trend.data[0].values.length, 1)
  })

  test('empty records still render the empty state with timePoints', () => {
    const { spec_token_trend } = processTokenChartData(
      [],
      'hour',
      t,
      2,
      undefined,
      hourPoints
    )
    assert.equal(spec_token_trend.data[0].values.length, 0)
    assert.equal(spec_token_trend.title.subtext, 'No data available')
  })

  test('without timePoints trend points come only from records', () => {
    const rows = [item(11, 'A', at('2026-11-03 10:00:00'), 100)]
    const { spec_token_trend } = processTokenChartData(rows, 'hour', t)
    const values = spec_token_trend.data[0].values
    assert.equal(values.length, 1)
    assert.equal(values[0].Time, '11-03 10:00')
  })
})
