import { test, expect } from '@playwright/test';
import { watchCsp } from './helpers';

test.describe('Content-Security-Policy (Admin)', () => {
  test('keine CSP-Verletzungen auf den Admin-Seiten', async ({ page }) => {
    const violations = await watchCsp(page);
    for (const url of ['/admin/users', '/admin/menu', '/admin/transactions', '/admin/stats', '/admin/settings', '/admin/audit', '/admin/deposits']) {
      const res = await page.goto(url);
      expect(res!.status(), url).toBe(200);
      expect(res!.headers()['content-security-policy'], url).toContain("default-src 'self'");
    }
    // Dialog path: deposit dialog opens without violations.
    await page.goto('/admin/users');
    await page.locator('tr', { hasText: 'testuser' }).first().getByRole('button', { name: 'Einzahlung' }).click();
    await expect(page.locator('#modal dialog[open]')).toBeVisible();
    expect(await violations()).toEqual([]);
  });
});
