import type { Page } from '@playwright/test'

import { expect, test } from '../fixtures/auth'

const PRICING_RESPONSE = {
  success: true,
  data: [
    {
      id: 100001,
      model_name: 'example-status-model',
      quota_type: 0,
      model_ratio: 1,
      completion_ratio: 1,
      enable_groups: ['default'],
    },
  ],
  vendors: [],
  group_ratio: { default: 1 },
  usable_group: { default: { desc: 'Default', ratio: 1 } },
  supported_endpoint: {},
  auto_groups: [],
}

class ModelSquarePage {
  constructor(private readonly page: Page) {}

  async interceptPricing() {
    await this.page.route('**/api/pricing', async (route) => {
      await route.fulfill({ json: PRICING_RESPONSE })
    })
  }

  async interceptEmptySummary() {
    const latestTs = Math.floor(Date.now() / 3_600_000) * 3_600
    await this.page.route('**/api/perf-metrics/summary*', async (route) => {
      await route.fulfill({
        json: {
          success: true,
          data: {
            models: [
              {
                model_name: 'example-status-model',
                avg_latency_ms: 500,
                success_rate: 100,
                avg_tps: 30,
                recent_series: Array.from({ length: 24 }, (_, index) => ({
                  ts: latestTs - (23 - index) * 3_600,
                  latency_ms: null,
                  success_rate: null,
                  source: 'none',
                })),
              },
            ],
          },
        },
      })
    })
  }

  async interceptObservedSummary(
    rate = 75,
    latestTs = Math.floor(Date.now() / 3_600_000) * 3_600
  ) {
    const recent_series = Array.from({ length: 24 }, (_, index) => ({
      ts: latestTs - (23 - index) * 3_600,
      latency_ms: 500,
      success_rate: index === 2 ? 75 : 100,
    }))
    await this.page.route('**/api/perf-metrics/summary*', async (route) => {
      await route.fulfill({
        json: {
          success: true,
          data: {
            models: [
              {
                model_name: 'example-status-model',
                avg_latency_ms: 500,
                success_rate: rate,
                avg_tps: 30,
                recent_series,
              },
            ],
          },
        },
      })
    })
  }

  async interceptChangingSummary(latestTs = 1796889600) {
    let requests = 0
    await this.page.route('**/api/perf-metrics/summary*', async (route) => {
      requests += 1
      const rate = requests === 1 ? 75 : 100
      await route.fulfill({
        json: {
          success: true,
          data: {
            models: [
              {
                model_name: 'example-status-model',
                avg_latency_ms: 500,
                success_rate: rate,
                avg_tps: 30,
                recent_series: [
                  {
                    ts: latestTs,
                    latency_ms: 500,
                    success_rate: rate,
                  },
                ],
              },
            ],
          },
        },
      })
    })
    return () => requests
  }

  async open() {
    await this.page.goto('/pricing')
  }

  hourlyStatus() {
    return this.page.getByRole('group', {
      name: /Hourly status \(last 24h\)|最近 24 小时状态/,
    })
  }
}

test.describe('model square hourly status', () => {
  test('keeps 24 observed hours on one row and pins a tap without opening details', async ({
    page,
  }) => {
    await page.clock.install({ time: new Date('2026-12-10T08:30:00Z') })
    const square = new ModelSquarePage(page)
    await square.interceptPricing()
    await square.interceptObservedSummary(95, 1796889600)

    for (const width of [1492, 390]) {
      await page.setViewportSize({ width, height: 931 })
      await square.open()
      const history = square.hourlyStatus()
      await expect(history).toBeVisible()
      await expect(history.getByRole('button')).toHaveCount(24)
      const boxes = await history.getByRole('button').evaluateAll((buttons) =>
        buttons.map((button) => {
          const rect = button.getBoundingClientRect()
          return {
            top: rect.top,
            left: rect.left,
            right: rect.right,
            width: rect.width,
          }
        })
      )

      expect(
        boxes.every((box) => box.top === boxes[0].top && box.width > 0)
      ).toBe(true)
      expect(boxes[0].left).toBeGreaterThanOrEqual(0)
      expect(boxes[23].right).toBeLessThanOrEqual(width)

      const selectedHour = history.getByRole('button').nth(2)
      await selectedHour.click()
      await expect(selectedHour).toHaveAttribute('aria-pressed', 'true')
      await expect(history.locator('..')).toContainText('75.0%')
      await expect(page.getByRole('dialog')).toHaveCount(0)
      expect(new URL(page.url()).pathname).toBe('/pricing')

      await selectedHour.click()
      await expect(selectedHour).toHaveAttribute('aria-pressed', 'false')
      await expect(history.locator('..')).toContainText('95.0%')
    }
  })

  test('hides the timeline when all 24 hours have no measurements', async ({
    page,
  }) => {
    const square = new ModelSquarePage(page)
    await square.interceptPricing()
    await square.interceptEmptySummary()
    await square.open()

    await expect(square.hourlyStatus()).toHaveCount(0)
    await expect(
      page.getByRole('button', {
        name: /View details · example-status-model|查看详情 · example-status-model/,
      })
    ).toBeVisible()
  })

  test('refreshes the hourly status after a minute without navigating away', async ({
    page,
  }) => {
    await page.clock.install({ time: new Date('2026-12-10T08:30:00Z') })
    const square = new ModelSquarePage(page)
    await square.interceptPricing()
    const requestCount = await square.interceptChangingSummary(1796889600)
    await square.open()
    const history = square.hourlyStatus()
    await expect(history.getByRole('button', { name: /75\.0%/ })).toBeVisible()

    await page.clock.fastForward(60_001)

    await expect(history.getByRole('button', { name: /100\.0%/ })).toBeVisible()
    expect(requestCount()).toBeGreaterThanOrEqual(2)
    expect(new URL(page.url()).pathname).toBe('/pricing')
  })

  test.describe('touch input', () => {
    test.use({
      hasTouch: true,
      isMobile: true,
      viewport: { width: 390, height: 844 },
    })

    test('tapping an hour selects its data and details open only from their button', async ({
      page,
    }) => {
      await page.clock.install({ time: new Date('2026-12-10T08:30:00Z') })
      const square = new ModelSquarePage(page)
      await square.interceptPricing()
      await square.interceptObservedSummary(95, 1796889600)
      await square.open()

      const history = square.hourlyStatus()
      const hour = history.getByRole('button').nth(2)
      await hour.tap()
      await expect(hour).toHaveAttribute('aria-pressed', 'true')
      await expect(history.locator('..')).toContainText('75.0%')
      await expect(page.getByRole('dialog')).toHaveCount(0)

      const detailsButton = page.getByRole('button', {
        name: /View details · example-status-model|查看详情 · example-status-model/,
      })
      const card = detailsButton.locator('xpath=ancestor::*[@data-slot="card"]')
      await expect(card).not.toHaveAttribute('role', 'button')
      await card.locator('[data-slot="card-content"] > div').first().tap()
      await expect(page.getByRole('dialog')).toHaveCount(0)

      await detailsButton.tap()
      await expect(page.getByRole('dialog')).toBeVisible()
    })
  })
})
