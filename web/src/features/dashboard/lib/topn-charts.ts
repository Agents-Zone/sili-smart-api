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
import type { TFunction } from 'i18next'

import { getCurrencyDisplay } from '@/lib/currency'
import { formatTokensInM } from '@/lib/format'
import { formatChartTime, type TimeGranularity } from '@/lib/time'

import type { ProcessedTokenChartData, ProcessedUserChartData } from '../types'
import { USER_COLORS } from './chart-colors'

type TFn = TFunction | ((key: string) => string)

// A record in the aggregated stream fed into a Top-N ranking + trend pair:
// which series it belongs to (by stable id), how to show that series, the
// hour-bucketed timestamp and the metric value (quota or token count).
export interface TopNRecord {
  seriesId: string
  label: string
  createdAt: number
  value: number
  // value 中来自提示词缓存的 token 数；提供时排行柱按缓存/非缓存堆叠
  cacheValue?: number
}

export interface TopNSeries {
  id: string
  label: string
}

// 排行柱按缓存/非缓存堆叠时的两段图例文案
export interface CacheSplit {
  cachedLabel: string
  uncachedLabel: string
}

// 区分缓存段与非缓存段的数据字段
const CACHE_SEGMENT_FIELD = 'Kind'

type ChartDatum = Record<string, unknown>

type TooltipItem = {
  key: string
  value: string | number
  datum?: ChartDatum
}

// 堆叠排行图中的一个数据段：某系列的缓存段或非缓存段
interface CacheSplitDatum {
  value: number
  // 所属系列的全部用量与缓存占比，供柱末标签与悬浮提示读取
  total: number
  cacheShare: number
  [key: string]: unknown
}

interface TopNChartOptions {
  // VChart data id and series field name, e.g. 'userRankData' / 'User'
  dataIdPrefix: string
  seriesField: string
  rankTitleKey: string
  trendTitleKey: string
  limit: number
  t: TFn
  // Queried date range shown in the chart subtext, e.g. '2026-10-07 ~ 2026-11-05'
  rangeLabel?: string
  // Explicit sorted trend x-axis time point labels; replaces the points
  // collected from data, used for the fixed 24-hour axis of a selected day.
  timePoints?: readonly string[]
  // Metric display formatting shared by labels, axes, tooltips and totals.
  formatValue: (raw: number) => string
  // 排行柱按缓存/非缓存堆叠；未提供时每个系列一根单色柱
  cacheSplit?: CacheSplit
}

export function renderQuotaCompat(rawQuota: number, digits = 4): string {
  const { config, meta } = getCurrencyDisplay()
  if (meta.kind === 'tokens') return rawQuota.toLocaleString()
  const usd = rawQuota / config.quotaPerUnit
  const rate = 'exchangeRate' in meta ? meta.exchangeRate : 1
  const symbol = 'symbol' in meta ? meta.symbol : '$'
  const value = usd * rate
  const fixed = value.toFixed(digits)
  if (Number.parseFloat(fixed) === 0 && rawQuota > 0 && value > 0) {
    return symbol + Math.pow(10, -digits).toFixed(digits)
  }
  return symbol + fixed
}

/**
 * Shared aggregation core for the ranking bar + trend area chart pairs used
 * by the user and token analytics sections: totals per series, Top-N cut,
 * per-time-bucket trend values with zero padding, and both VChart specs.
 */
export function buildTopNChartSpecs(
  records: TopNRecord[],
  timeGranularity: TimeGranularity,
  options: TopNChartOptions
): {
  rank: Record<string, unknown>
  trend: Record<string, unknown>
  rankBarCount: number
} {
  const tt = options.t
  const limit = options.limit
  const seriesField = options.seriesField
  const formatVal = options.formatValue

  const emptySubtext = options.rangeLabel
    ? `${options.rangeLabel} · ${tt('No data available')}`
    : tt('No data available')

  if (!records || records.length === 0) {
    return {
      rankBarCount: 0,
      rank: {
        type: 'bar',
        data: [{ id: `${options.dataIdPrefix}RankData`, values: [] }],
        xField: 'value',
        yField: seriesField,
        seriesField,
        direction: 'horizontal',
        title: {
          visible: true,
          text: tt(options.rankTitleKey),
          subtext: emptySubtext,
        },
        legends: { visible: false },
        color: { type: 'ordinal', range: USER_COLORS },
        background: { fill: 'transparent' },
      },
      trend: {
        type: 'area',
        data: [{ id: `${options.dataIdPrefix}TrendData`, values: [] }],
        xField: 'Time',
        yField: 'value',
        seriesField,
        title: {
          visible: true,
          text: tt(options.trendTitleKey),
          subtext: emptySubtext,
        },
        legends: { visible: true, selectMode: 'single' },
        color: { type: 'ordinal', range: USER_COLORS },
        point: { visible: false },
        background: { fill: 'transparent' },
      },
    }
  }

  const seriesTotal = new Map<string, number>()
  records.forEach((record) => {
    seriesTotal.set(
      record.seriesId,
      (seriesTotal.get(record.seriesId) || 0) + (Number(record.value) || 0)
    )
  })

  const sorted = [...seriesTotal.entries()].sort((a, b) => b[1] - a[1])
  const topIds = sorted.slice(0, limit).map(([id]) => id)
  const topIdSet = new Set(topIds)
  const totalValue = sorted.slice(0, limit).reduce((s, [, v]) => s + v, 0)

  const labelById = new Map<string, string>()
  records.forEach((record) => {
    if (!labelById.has(record.seriesId)) {
      labelById.set(record.seriesId, record.label)
    }
  })

  const labelOf = (id: string): string => labelById.get(id) ?? id

  const rankValues = sorted.slice(0, limit).map(([id, value]) => ({
    [seriesField]: labelOf(id),
    value,
  }))

  const colorMap = topIds.reduce<Record<string, string>>((acc, id, i) => {
    acc[labelOf(id)] = USER_COLORS[i % USER_COLORS.length]
    return acc
  }, {})

  const timeSeriesMap = new Map<string, Map<string, number>>()
  const allTimePoints = new Set<string>()

  records.forEach((record) => {
    const timeKey = formatChartTime(record.createdAt, timeGranularity)
    allTimePoints.add(timeKey)
    if (!topIdSet.has(record.seriesId)) return
    const map = timeSeriesMap.get(timeKey) ?? new Map<string, number>()
    timeSeriesMap.set(timeKey, map)
    map.set(
      record.seriesId,
      (map.get(record.seriesId) || 0) + (Number(record.value) || 0)
    )
  })

  // Explicit points replace the data-derived axis; records outside the
  // explicit list are defensive leftovers (the API filters by window).
  const sortedTimePoints =
    options.timePoints && options.timePoints.length > 0
      ? [...options.timePoints].sort()
      : [...allTimePoints].sort()
  const trendValues = sortedTimePoints.flatMap((time) =>
    topIds.map((id) => {
      const v = timeSeriesMap.get(time)?.get(id) || 0
      return {
        Time: time,
        [seriesField]: labelOf(id),
        value: v,
      }
    })
  )

  const totalSubtext = options.rangeLabel
    ? `${options.rangeLabel} · ${tt('Total:')} ${formatVal(totalValue)}`
    : `${tt('Total:')} ${formatVal(totalValue)}`

  return {
    rankBarCount: rankValues.length,
    rank: options.cacheSplit
      ? buildCacheSplitRank(
          sorted.slice(0, limit),
          records,
          options,
          options.cacheSplit,
          labelOf,
          totalSubtext
        )
      : {
          type: 'bar',
          data: [{ id: `${options.dataIdPrefix}RankData`, values: rankValues }],
          xField: 'value',
          yField: seriesField,
          seriesField,
          direction: 'horizontal',
          title: {
            visible: true,
            text: tt(options.rankTitleKey),
            subtext: totalSubtext,
          },
          legends: { visible: false },
          bar: {
            state: { hover: { stroke: '#000', lineWidth: 1 } },
          },
          label: {
            visible: true,
            position: 'outside',
            formatMethod: (value: number) => formatVal(value),
            style: { fontSize: 11 },
          },
          axes: [
            { orient: 'left', type: 'band' },
            { orient: 'bottom', type: 'linear', visible: false },
          ],
          tooltip: {
            mark: {
              content: [
                {
                  key: (datum: Record<string, unknown>) => datum?.[seriesField],
                  value: (datum: Record<string, unknown>) =>
                    formatVal(Number(datum?.value) || 0),
                },
              ],
              updateContent: (
                array: Array<{
                  key: string
                  value: string | number
                  datum?: Record<string, unknown>
                }>
              ) => {
                for (let i = 0; i < array.length; i++) {
                  const value = array[i].datum?.value
                  const raw =
                    value === undefined ? array[i].value : Number(value)
                  array[i].value = formatVal(Number(raw) || 0)
                }
                return array
              },
            },
          },
          color: { specified: colorMap },
          background: { fill: 'transparent' },
          animation: true,
        },
    trend: {
      type: 'area',
      data: [{ id: `${options.dataIdPrefix}TrendData`, values: trendValues }],
      xField: 'Time',
      yField: 'value',
      seriesField,
      stack: false,
      title: {
        visible: true,
        text: tt(options.trendTitleKey),
        subtext: totalSubtext,
      },
      legends: { visible: true, selectMode: 'single' },
      axes: [
        { orient: 'bottom', type: 'band' },
        {
          orient: 'left',
          type: 'linear',
          label: {
            formatMethod: (value: number) => formatVal(value),
          },
        },
      ],
      tooltip: {
        mark: {
          content: [
            {
              key: (datum: Record<string, unknown>) => datum?.[seriesField],
              value: (datum: Record<string, unknown>) =>
                formatVal(Number(datum?.value) || 0),
            },
          ],
        },
        dimension: {
          content: [
            {
              key: (datum: Record<string, unknown>) => datum?.[seriesField],
              value: (datum: Record<string, unknown>) =>
                Number(datum?.value) || 0,
            },
          ],
          updateContent: (
            array: Array<{
              key: string
              value: string | number
            }>
          ) => {
            array.sort(
              (a, b) => (Number(b.value) || 0) - (Number(a.value) || 0)
            )
            let sum = 0
            for (let i = 0; i < array.length; i++) {
              const v = Number(array[i].value) || 0
              sum += v
              array[i].value = formatVal(v)
            }
            array.unshift({
              key: tt('Total:'),
              value: formatVal(sum),
            })
            return array
          },
        },
      },
      area: {
        style: {
          fillOpacity: 0.15,
          curveType: 'monotone',
        },
      },
      line: {
        style: {
          lineWidth: 2,
          curveType: 'monotone',
        },
      },
      point: { visible: false },
      color: { specified: colorMap },
      background: { fill: 'transparent' },
      animation: true,
    },
  }
}

// 每个系列一根堆叠柱：柱长为全部用量，分为非缓存与缓存两段，
// 柱末标签显示全部用量与缓存占比
function buildCacheSplitRank(
  ranked: [string, number][],
  records: TopNRecord[],
  options: TopNChartOptions,
  cacheSplit: CacheSplit,
  labelOf: (id: string) => string,
  totalSubtext: string
): Record<string, unknown> {
  const tt = options.t
  const seriesField = options.seriesField
  const formatVal = options.formatValue
  const { cachedLabel, uncachedLabel } = cacheSplit

  const cachedById = new Map<string, number>()
  records.forEach((record) => {
    if (!record.cacheValue) return
    cachedById.set(
      record.seriesId,
      (cachedById.get(record.seriesId) || 0) + record.cacheValue
    )
  })

  const values = ranked.flatMap(([id, total]) => {
    const cached = Math.min(Math.max(cachedById.get(id) || 0, 0), total)
    const shared = {
      [seriesField]: labelOf(id),
      total,
      cacheShare: total > 0 ? cached / total : 0,
    }
    return [
      {
        ...shared,
        [CACHE_SEGMENT_FIELD]: uncachedLabel,
        value: total - cached,
      },
      { ...shared, [CACHE_SEGMENT_FIELD]: cachedLabel, value: cached },
    ]
  })

  return {
    type: 'bar',
    data: [{ id: `${options.dataIdPrefix}RankData`, values }],
    xField: 'value',
    yField: seriesField,
    seriesField: CACHE_SEGMENT_FIELD,
    stack: true,
    direction: 'horizontal',
    title: {
      visible: true,
      text: tt(options.rankTitleKey),
      subtext: totalSubtext,
    },
    // 图例仅用于说明两段含义，点击不隐藏任何一段
    legends: {
      visible: true,
      orient: 'top',
      position: 'end',
      filter: false,
    },
    bar: {
      state: { hover: { stroke: '#000', lineWidth: 1 } },
    },
    label: {
      visible: true,
      position: 'outside',
      // 每段都会生成标签；缓存段位于堆叠外侧，只保留它的标签，
      // 标签正好落在整根柱的末端。一项都识别不出时保留全部，避免标签消失
      dataFilter: (items: { data?: CacheSplitDatum }[]) => {
        const cached = items.filter(
          (item) => item.data?.[CACHE_SEGMENT_FIELD] === cachedLabel
        )
        return cached.length > 0 ? cached : items
      },
      formatMethod: (_text: string, datum: CacheSplitDatum) =>
        `${formatVal(datum.total)} · ${Math.round(datum.cacheShare * 100)}%`,
      style: { fontSize: 11 },
    },
    axes: [
      { orient: 'left', type: 'band' },
      // 上限留出余量，最长的柱也能把标签留在柱外
      {
        orient: 'bottom',
        type: 'linear',
        visible: false,
        expand: { max: 0.22 },
      },
    ],
    tooltip: {
      mark: {
        content: [
          {
            key: (datum: ChartDatum) =>
              `${datum?.[seriesField]} · ${datum?.[CACHE_SEGMENT_FIELD]}`,
            value: (datum: ChartDatum) => formatVal(Number(datum?.value) || 0),
          },
        ],
      },
      dimension: {
        content: [
          {
            key: (datum: ChartDatum) =>
              String(datum?.[CACHE_SEGMENT_FIELD] ?? ''),
            value: (datum: ChartDatum) => Number(datum?.value) || 0,
          },
        ],
        updateContent: (array: TooltipItem[]) => {
          let total = 0
          let cached = 0
          for (const item of array) {
            const raw = Number(item.value) || 0
            total += raw
            if (item.key === cachedLabel) cached = raw
            item.value = formatVal(raw)
          }
          const share = total > 0 ? cached / total : 0
          array.unshift(
            { key: tt('Total:'), value: formatVal(total) },
            {
              key: tt('Cache share'),
              value: `${Math.round(share * 100)}%`,
            }
          )
          return array
        },
      },
    },
    color: {
      domain: [uncachedLabel, cachedLabel],
      range: [USER_COLORS[0], USER_COLORS[1]],
    },
    background: { fill: 'transparent' },
    animation: true,
  }
}

// Kept for the exported signatures used by index.ts; the specs themselves
// come from the shared core above.
export function buildUserChartSpecs(
  records: TopNRecord[],
  timeGranularity: TimeGranularity,
  t: TFn,
  limit: number,
  rangeLabel?: string
): ProcessedUserChartData {
  const { rank, trend, rankBarCount } = buildTopNChartSpecs(
    records,
    timeGranularity,
    {
      dataIdPrefix: 'user',
      seriesField: 'User',
      rankTitleKey: 'User Consumption Ranking',
      trendTitleKey: 'User Consumption Trend',
      limit,
      t,
      rangeLabel,
      formatValue: (raw) => renderQuotaCompat(raw, 2),
    }
  )
  return {
    spec_user_rank: rank,
    spec_user_trend: trend,
    rankBarCount,
  }
}

export function buildTokenChartSpecs(
  records: TopNRecord[],
  timeGranularity: TimeGranularity,
  t: TFn,
  limit: number,
  rangeLabel?: string,
  timePoints?: readonly string[],
  cacheSplit?: CacheSplit
): ProcessedTokenChartData {
  const { rank, trend, rankBarCount } = buildTopNChartSpecs(
    records,
    timeGranularity,
    {
      dataIdPrefix: 'token',
      seriesField: 'Token',
      rankTitleKey: 'Token Usage Ranking',
      trendTitleKey: 'Token Usage Trend',
      limit,
      t,
      rangeLabel,
      timePoints,
      cacheSplit,
      formatValue: formatTokensInM,
    }
  )
  return {
    spec_token_rank: rank,
    spec_token_trend: trend,
    rankBarCount,
  }
}
