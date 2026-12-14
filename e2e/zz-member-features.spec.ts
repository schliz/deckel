import { test, expect } from '@playwright/test';
import fs from 'fs';
import { adminDeposit, profileBalance, roleContext } from './helpers';

// Runs as the regular user, after the older member specs (alphabetical order,
// shared DB). Every test leaves the balance as it found it (later kiosk specs
// rely on testuser being drainable below the limit).

const bierRow = (page: any) => page.locator('#menu-categories li.list-row', { hasText: 'Bier' });

test.describe.configure({ mode: 'serial' });

test.describe('Member features', () => {
  test('Bestellbestätigung — bildschirmfüllend, nur OK, Storno über Transaktionen', async ({ page }) => {
    const before = await profileBalance(page);
    await page.goto('/');
    await bierRow(page).click();
    // Opened by pointer: the dialog itself has focus, not its first button
    // (iOS Safari would draw a focus ring on that button).
    await expect(page.locator('#modal dialog[open]')).toBeVisible();
    expect(await page.evaluate(() => document.activeElement?.tagName)).toBe('DIALOG');
    await page.locator('#order-confirm-btn').click();
    const dialog = page.locator('#modal dialog[open]');
    await expect(dialog).toContainText('Bestellung gebucht!');
    expect(await page.evaluate(() => document.activeElement?.tagName)).toBe('DIALOG');

    // Fills the viewport and offers exactly one button (no undo next to OK).
    const box = await dialog.locator('.modal-box').boundingBox();
    // Desktop browsers keep a scrollbar gutter (<= 20px) next to the open dialog.
    const vp = await page.evaluate(() => ({ w: window.innerWidth, h: window.innerHeight }));
    expect(box!.width).toBeGreaterThanOrEqual(vp.w - 20);
    expect(Math.abs(box!.height - vp.h)).toBeLessThanOrEqual(1);
    await expect(dialog.locator('button')).toHaveCount(1);
    await dialog.locator('button', { hasText: 'OK' }).click();
    await expect(page.locator('#modal dialog[open]')).toHaveCount(0);

    await page.goto('/transactions');
    await page.locator('#transaction-list button', { hasText: 'Stornieren' }).first().click();
    await page.locator('#modal dialog[open] .btn.btn-error').click();
    await expect(page.locator('#modal dialog[open]')).toHaveCount(0);
    expect(await profileBalance(page)).toBe(before);
  });

  test('Doppelter Submit — erneut gesendete Bestellung mit gleichem Schlüssel bucht nur einmal', async ({ page }) => {
    const before = await profileBalance(page);
    await page.goto('/');

    let captured: { headers: Record<string, string>; body: string } | null = null;
    await page.route('**/menu/order', async (route) => {
      const req = route.request();
      captured = { headers: await req.allHeaders(), body: req.postData() ?? '' };
      await route.continue();
    });

    await bierRow(page).click();
    await page.locator('#order-confirm-btn').click();
    await expect(page.locator('#modal dialog[open]')).toContainText('Bestellung gebucht!');
    expect(captured).not.toBeNull();
    expect(captured!.body).toContain('idempotency_key=');

    const headers = { ...captured!.headers };
    for (const h of ['host', 'content-length', 'cookie', 'connection']) delete headers[h];
    const replay = await page.request.post('/menu/order', { headers, data: captured!.body });
    expect(replay.status()).toBe(200);
    expect(await replay.text()).toContain('Bestellung gebucht!');

    // Exactly one Bier (2,00 EUR Helfer price) was booked, not two.
    const after = await profileBalance(page);
    expect(before - after).toBe(200);

    // Restore the balance: cancel the (single) booking via the history.
    await page.goto('/transactions');
    const cancel = page.locator('#transaction-list button', { hasText: 'Stornieren' }).first();
    await cancel.click();
    await page.locator('#modal dialog[open] .btn.btn-error').click();
    await expect(page.locator('#modal dialog[open]')).toHaveCount(0);
    expect(await profileBalance(page)).toBe(before);
  });

  test('Favoriten — Stern fügt Getränk der Favoritenzeile hinzu und entfernt es wieder', async ({ page }) => {
    await page.goto('/');
    await expect(page.locator('#favorites-row')).not.toContainText('Mate');

    await page.locator('#menu-categories [data-fav-item="2"]').click();
    await expect(page.locator('#favorites-row')).toContainText('Favoriten');
    await expect(page.locator('#favorites-row')).toContainText('Mate');

    await page.reload();
    await expect(page.locator('#favorites-row')).toContainText('Mate');

    await page.locator('#favorites-row [data-fav-item="2"]').click();
    await expect(page.locator('#favorites-row')).not.toContainText('Mate');
  });

  test('Zuletzt bestellt — bestelltes Getränk erscheint in der Zeile', async ({ page }) => {
    await page.goto('/');
    await expect(page.locator('#recent-row')).toContainText('Zuletzt bestellt');
    await expect(page.locator('#recent-row')).toContainText('Bier');
  });

  test('Kartensuche — filtert Getränke nach Name', async ({ page }) => {
    await page.goto('/');
    await page.locator('#menu-search').fill('chip');
    await expect(page.locator('#menu-categories li[data-item-name="Chips"]')).toBeVisible();
    await expect(page.locator('#menu-categories li[data-item-name="Bier"]')).toBeHidden();
    await expect(page.locator('#menu-categories li[data-item-name="Mate"]')).toBeHidden();

    await page.locator('#menu-search').fill('');
    await expect(page.locator('#menu-categories li[data-item-name="Bier"]')).toBeVisible();
  });

  test('Buchungshinweise — Einzahlung durch Admin erscheint und verschwindet nach "Gesehen"', async ({ page, browser }) => {
    // Clear anything pending from earlier specs first.
    await page.goto('/');
    if (await page.locator('#booking-notices-seen').count()) {
      await page.locator('#booking-notices-seen').click();
      await expect(page.locator('#booking-notices-seen')).toHaveCount(0);
    }

    const admin = await roleContext(browser, 'admin');
    await adminDeposit(admin, 'testuser', '2', 'Hinweis-Test');
    await admin.close();

    await page.goto('/');
    const notices = page.locator('#booking-notices');
    await expect(notices).toContainText('Neue Buchungen auf deinem Deckel');
    await expect(notices).toContainText('Hinweis-Test');
    await expect(notices).toContainText('2,00');

    await page.locator('#booking-notices-seen').click();
    await expect(page.locator('#booking-notices-seen')).toHaveCount(0);
    await expect(notices).not.toContainText('Neue Buchungen');

    await page.reload();
    await expect(page.locator('#booking-notices-seen')).toHaveCount(0);

    // Keep the balance neutral for later specs: spend the 2,00 EUR again.
    await bierRow(page).click();
    await page.locator('#order-confirm-btn').click();
    await expect(page.locator('#modal dialog[open]')).toContainText('Bestellung gebucht!');
  });

  test('Kontoauszug — Monatsübersicht und CSV-Download', async ({ page }) => {
    await page.goto('/profile');
    await expect(page.locator('#statement-month')).toBeVisible();
    for (const id of ['purchases', 'custom', 'deposits', 'cancellations', 'net', 'closing']) {
      await expect(page.locator(`#statement-${id}`)).toContainText('€');
    }
    // This month has bookings from earlier specs.
    await expect(page.locator('#statement-purchases')).not.toHaveText(/^0,00/);

    const [download] = await Promise.all([
      page.waitForEvent('download'),
      page.locator('#statement-csv').click(),
    ]);
    expect(download.suggestedFilename()).toMatch(/^deckel-kontoauszug-\d{4}-\d{2}\.csv$/);
    const content = fs.readFileSync((await download.path())!, 'utf8');
    expect(content.split('\n').length).toBeGreaterThan(1);
    expect(content).toContain('Bier');
  });
});
