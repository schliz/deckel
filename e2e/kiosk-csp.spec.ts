import { test, expect } from '@playwright/test';
import { watchCsp } from './helpers';

test.describe('Content-Security-Policy (Kiosk)', () => {
  test('keine CSP-Verletzungen im Kiosk-Ablauf', async ({ page }) => {
    const violations = await watchCsp(page);
    const res = await page.goto('/kiosk');
    expect(res!.headers()['content-security-policy']).toContain("script-src 'self'");
    await page.locator('a.card', { hasText: 'Bier' }).click();
    await page.locator('.user-card', { hasText: 'Test User' }).click();
    await page.locator('#qty-plus').click();
    await page.goto('/kiosk/history');
    expect(await violations()).toEqual([]);
  });
});
