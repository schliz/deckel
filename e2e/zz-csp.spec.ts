import { test, expect } from '@playwright/test';
import { watchCsp } from './helpers';

test.describe('Content-Security-Policy (Mitglied)', () => {
  test('Header gesetzt und keine CSP-Verletzungen auf den Hauptseiten', async ({ page }) => {
    const violations = await watchCsp(page);
    const res = await page.goto('/');
    const csp = res!.headers()['content-security-policy'];
    expect(csp).toContain("script-src 'self'");
    expect(csp).not.toContain("script-src 'self' 'unsafe-inline'");

    // Exercise HTMX + dialogs too: open and close the order dialog.
    await page.locator('#menu-categories li.list-row', { hasText: 'Bier' }).click();
    await expect(page.locator('#modal dialog[open]')).toBeVisible();
    await page.locator('#modal dialog[open] [data-close-modal]').click();

    for (const url of ['/transactions', '/profile', '/']) {
      await page.goto(url);
      await expect(page.locator('#header-stats')).toContainText('Guthaben:', { timeout: 10000 });
    }
    expect(await violations()).toEqual([]);
  });
});
