import { test, expect } from '@playwright/test';
import { editSettings, roleContext } from './helpers';

// Admin privacy switch "Rangliste und Gesamtsaldo für Mitglieder anzeigen".
// Runs in the admin project; the member view uses the user storage state.
test.describe.configure({ mode: 'serial' });

test.describe('Datenschutz: Rangliste', () => {
  test('Rangliste ausblenden — Mitglied sieht keine Rangliste, Admin schon', async ({ browser, context }) => {
    const userCtx = await roleContext(browser, 'user');
    try {
      await editSettings(context, async (page) => {
        await page.locator('#s-show_leaderboard').setChecked(false);
      });

      const member = await userCtx.newPage();
      await member.goto('/');
      const memberStats = member.locator('#header-stats');
      await expect(memberStats).toContainText('Guthaben:', { timeout: 10000 });
      await expect(memberStats).not.toContainText('Platz');
      await expect(memberStats).not.toContainText('Saldo Gesamtliste');

      const admin = await context.newPage();
      await admin.goto('/');
      const adminStats = admin.locator('#header-stats');
      await expect(adminStats).toContainText('Platz', { timeout: 10000 });
      await expect(adminStats).toContainText('Saldo Gesamtliste');
      await expect(adminStats).toContainText('Offene Schulden');
    } finally {
      await editSettings(context, async (page) => {
        await page.locator('#s-show_leaderboard').setChecked(true);
      });
    }

    const member = await userCtx.newPage();
    await member.goto('/');
    await expect(member.locator('#header-stats')).toContainText('Platz', { timeout: 10000 });
    await expect(member.locator('#header-stats')).toContainText('Saldo Gesamtliste');
    await userCtx.close();
  });
});
