import { test, expect, Page } from '@playwright/test';
import { editSettings, kioskCancelLatest, roleContext, setLimits } from './helpers';

// Spending-limit boundary and kiosk privacy mode, on a dedicated seeded user
// ("Limit Probe", id 910, balance 0, Helfer price of Bier = 2,00 EUR).
// The user is activated through the admin UI for the duration of this file and
// deactivated again at the end (active users change rank totals).

test.describe.configure({ mode: 'serial' });

const PROBE_ID = 910;

async function setProbeActive(browser: any, active: boolean) {
  const ctx = await roleContext(browser, 'admin');
  const page = await ctx.newPage();
  await page.goto('/admin/users');
  const toggle = page.locator(`#user-row-${PROBE_ID} .toggle-success`);
  if ((await toggle.isChecked()) !== active) {
    await toggle.click();
    await page.locator('#modal dialog[open]').getByRole('button', { name: 'Bestätigen' }).click();
    await expect(page.locator('#modal dialog[open]')).toHaveCount(0);
  }
  await ctx.close();
}

async function setPrivacy(browser: any, on: boolean) {
  const ctx = await roleContext(browser, 'admin');
  await editSettings(ctx, (p) => p.locator('#s-kiosk_hide_balances').setChecked(on));
  await ctx.close();
}

/** Raw kiosk order as the HTMX form would send it (bypasses client-side checks). */
async function postKioskOrder(page: Page, quantity: number) {
  await page.goto('/kiosk');
  const token = await page.locator('meta[name="csrf-token"]').getAttribute('content');
  return page.request.post('/kiosk/order', {
    headers: { 'X-CSRF-Token': token!, 'HX-Request': 'true' },
    form: { item_id: '1', user_id: String(PROBE_ID), quantity: String(quantity), idempotency_key: crypto.randomUUID() },
  });
}

async function orderViaUi(page: Page) {
  await page.goto('/kiosk');
  await page.locator('a.card', { hasText: 'Bier' }).click();
  await page.locator('.user-card', { hasText: 'Limit Probe' }).click();
  await page.locator('#confirm-btn').click();
  const dialog = page.locator('#modal dialog[open]');
  await expect(dialog).toContainText('Bestellung gebucht!');
  return dialog;
}

const probeCard = (page: Page) => page.locator('.user-card', { hasText: 'Limit Probe' });

async function openUserList(page: Page) {
  await page.goto('/kiosk');
  await page.locator('a.card', { hasText: 'Bier' }).click();
  await expect(probeCard(page)).toBeVisible();
}

test.describe('Ausgabelimit-Grenze am Kiosk', () => {
  test('Vorbereitung: Probe-Nutzer aktiv, Limit 3,00 EUR', async ({ browser }) => {
    await setProbeActive(browser, true);
    const admin = await roleContext(browser, 'admin');
    await setLimits(admin, { hard: '3', enabled: true });
    await admin.close();
  });

  test('Überschreiten des Limits wird abgelehnt', async ({ page }) => {
    // 2 x 2,00 = 4,00 > 3,00 limit
    const res = await postKioskOrder(page, 2);
    expect(res.status()).toBe(400);
    expect(await res.text()).toContain('Ausgabenlimit würde überschritten');

    await openUserList(page);
    await expect(probeCard(page)).toContainText('0,00');
  });

  test('Landen exakt auf dem Limit ist erlaubt, danach ist der Nutzer gesperrt', async ({ page, browser }) => {
    const admin = await roleContext(browser, 'admin');
    await setLimits(admin, { hard: '2', enabled: true });
    await admin.close();

    const dialog = await orderViaUi(page);
    // No undo in the success dialog; cancelling under Letzte Buchungen restores the balance.
    await expect(dialog.locator('button')).toHaveCount(1);
    await dialog.locator('button', { hasText: 'Fertig' }).click();
    await page.waitForURL(/\/kiosk$/);
    await kioskCancelLatest(page, 'Limit Probe');
    await openUserList(page);
    await expect(probeCard(page)).toContainText('0,00');
    await expect(probeCard(page).locator('.badge')).toHaveCount(0);

    // Book again and keep it: balance -2,00 == -limit.
    await orderViaUi(page);
    await openUserList(page);
    await expect(probeCard(page)).toContainText('-2,00');
    await expect(probeCard(page).locator('.badge')).toContainText('Limit erreicht');

    // Any further debit is refused.
    const res = await postKioskOrder(page, 1);
    expect(res.status()).toBe(400);
    expect(await res.text()).toContain('Ausgabenlimit');
  });
});

test.describe('Kiosk-Datenschutzmodus', () => {
  test('blendet Salden aus, zeigt nur "gesperrt" und versteckt das neue Guthaben', async ({ page, browser }) => {
    await setPrivacy(browser, true);
    const admin = await roleContext(browser, 'admin');
    await setLimits(admin, { hard: '5', enabled: true }); // probe (-2,00) not blocked
    await admin.close();

    // Success dialog hides the new balance.
    const dialog = await orderViaUi(page);
    await expect(dialog).not.toContainText('Guthaben');
    await expect(dialog).not.toContainText('Niedriges Guthaben');
    await dialog.locator('[data-close-modal]').click();

    // Limit 3,00: probe is at -4,00, i.e. blocked.
    const admin2 = await roleContext(browser, 'admin');
    await setLimits(admin2, { hard: '3', enabled: true });
    await admin2.close();

    await openUserList(page);
    const cards = page.locator('.user-card');
    expect(await cards.count()).toBeGreaterThan(0);
    for (const t of await cards.allInnerTexts()) expect(t).not.toMatch(/€|\d,\d\d/);
    await expect(probeCard(page).locator('.badge')).toHaveText('gesperrt');
    await expect(page.locator('.user-card', { hasText: 'Test User' }).locator('.badge')).toHaveCount(0);

    // Confirm page: no balance, but a block notice and disabled button.
    await probeCard(page).click();
    await expect(page.locator('#confirm-btn')).toBeDisabled();
    await expect(page.locator('.alert-error')).toContainText('Gesperrt');
    await expect(page.locator('body')).not.toContainText('Guthaben:');
  });

  test('Aufräumen: Datenschutzmodus aus, Limit zurück, Probe-Nutzer inaktiv', async ({ page, browser }) => {
    await setPrivacy(browser, false);
    const admin = await roleContext(browser, 'admin');
    await setLimits(admin, { hard: '20', enabled: true });
    await admin.close();

    // Balances are visible again.
    await openUserList(page);
    await expect(probeCard(page)).toContainText('€');

    await setProbeActive(browser, false);
  });
});
