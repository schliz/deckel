import { test, expect } from '@playwright/test';
import { kioskCancelLatest, roleContext, setLimits } from './helpers';

// Kiosk PIN: set on the profile (as the member), required at the kiosk, wrong
// tries are counted, 5 wrong tries lock for 5 minutes. The PIN is removed again
// at the end (removal also clears the lockout) so later specs are unaffected.

test.describe.configure({ mode: 'serial' });

const PIN = '4711';

async function enterPin(page: any, pin: string) {
  await page.locator('[data-pin-clear]').click();
  for (const d of pin) await page.locator(`[data-pin-key="${d}"]`).click();
}

async function toConfirm(page: any) {
  await page.goto('/kiosk');
  await page.locator('a.card', { hasText: 'Bier' }).click();
  await page.locator('.user-card', { hasText: 'Test User' }).click();
}

test.describe('Kiosk-PIN', () => {
  test('PIN am Profil setzen', async ({ browser }) => {
    const admin = await roleContext(browser, 'admin');
    await setLimits(admin, { hard: '20', enabled: false });
    await admin.close();

    const ctx = await roleContext(browser, 'user');
    const page = await ctx.newPage();
    await page.goto('/profile');
    await page.locator('#kiosk-pin-new').fill(PIN);
    await page.locator('#kiosk-pin-confirm').fill(PIN);
    await page.locator('#kiosk-pin-save').click();
    await expect(page.locator('#toast-zone .alert-success').last()).toContainText('Kiosk-PIN gespeichert');
    await expect(page.locator('#kiosk-pin-remove')).toBeVisible();
    await ctx.close();
  });

  test('Kiosk verlangt PIN, falsche PIN zeigt Restversuche, richtige PIN bucht', async ({ page }) => {
    await page.goto('/kiosk');
    await page.locator('a.card', { hasText: 'Bier' }).click();
    await expect(page.locator('.user-card', { hasText: 'Test User' }).locator('.pin-lock')).toBeVisible();
    await page.locator('.user-card', { hasText: 'Test User' }).click();

    await expect(page.locator('#kiosk-pin-input')).toBeVisible();
    await enterPin(page, '0000');
    await page.locator('#confirm-btn').click();
    await expect(page.locator('#toast-zone .alert-error').last()).toContainText('Falsche PIN. Noch 4 Versuche.');
    await expect(page.locator('#modal dialog[open]')).toHaveCount(0);

    await enterPin(page, PIN);
    await page.locator('#confirm-btn').click();
    const dialog = page.locator('#modal dialog[open]');
    await expect(dialog).toContainText('Bestellung gebucht!');
    await dialog.locator('button', { hasText: 'Fertig' }).click();
    await expect(page.locator('#modal dialog[open]')).toHaveCount(0);
    await page.waitForURL(/\/kiosk$/);
    await kioskCancelLatest(page, 'Test User');
  });

  test('5 falsche Versuche sperren die PIN-Eingabe', async ({ page }) => {
    await toConfirm(page);
    for (let i = 1; i <= 4; i++) {
      await enterPin(page, '1111');
      await page.locator('#confirm-btn').click();
      await expect(page.locator('#toast-zone .alert-error').last()).toContainText(`Falsche PIN. Noch ${5 - i} Versuch`);
    }
    await enterPin(page, '1111');
    await page.locator('#confirm-btn').click();
    await expect(page.locator('#toast-zone .alert-error').last()).toContainText('PIN-Eingabe für 5 Minuten gesperrt');

    // Even the correct PIN is refused while locked.
    await enterPin(page, PIN);
    await page.locator('#confirm-btn').click();
    await expect(page.locator('#toast-zone .alert-error').last()).toContainText('PIN-Eingabe gesperrt');
    await expect(page.locator('#modal dialog[open]')).toHaveCount(0);
  });

  test('PIN entfernen: Kiosk verlangt keine PIN mehr', async ({ browser, page }) => {
    const ctx = await roleContext(browser, 'user');
    const upage = await ctx.newPage();
    await upage.goto('/profile');
    await upage.locator('#kiosk-pin-remove').click();
    await expect(upage.locator('#toast-zone .alert-success').last()).toContainText('Kiosk-PIN entfernt');
    await expect(upage.locator('#kiosk-pin-remove')).toHaveCount(0);
    await ctx.close();

    await toConfirm(page);
    await expect(page.locator('#kiosk-pin-input')).toHaveCount(0);
    await expect(page.locator('#confirm-btn')).toBeEnabled();

    const admin = await roleContext(browser, 'admin');
    await setLimits(admin, { hard: '20', enabled: true });
    await admin.close();
  });
});
