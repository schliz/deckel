import { test, expect } from '@playwright/test';
import { parseCents } from './helpers';

// Admin-side hardening and admin features. Runs after admin-users.spec.ts
// (shared DB) and leaves balances/settings as it found them, except for the
// deposits it books on testadmin (testuser's balance is relied on by kiosk specs).

test.describe.configure({ mode: 'serial' });

const userBalance = async (page: any, name: string) => {
  await page.goto('/admin/users');
  const row = page.locator('tr', { hasText: name }).first();
  return parseCents(await row.locator('td').nth(2).innerText());
};

async function openDeposit(page: any, name: string) {
  await page.goto('/admin/users');
  await page.locator('tr', { hasText: name }).first().getByRole('button', { name: 'Einzahlung' }).click();
  const dialog = page.locator('#modal dialog[open]');
  await expect(dialog).toContainText('Einzahlung für');
  return dialog;
}

test.describe('Strenge Betragsprüfung & Fehler-Toast', () => {
  for (const bad of ['1.000', 'inf', '1e3']) {
    test(`Einzahlung mit "${bad}" wird serverseitig abgelehnt (Fehler-Toast, Dialog bleibt offen)`, async ({ page }) => {
      const before = await userBalance(page, 'testadmin');
      const dialog = await openDeposit(page, 'testadmin');

      // The browser pattern would stop these inputs; bypass it to hit the server.
      await dialog.locator('form[hx-post*="/deposit"]').evaluate((f: HTMLFormElement) => (f.noValidate = true));
      await page.locator('#deposit-amount').fill(bad);
      await page.locator('#deposit-confirm-btn').click();

      const toast = page.locator('#toast-zone .alert-error');
      await expect(toast.last()).toBeVisible();
      await expect(toast.last()).toContainText(/Ungültiger Betrag|mehrdeutig/);
      await expect(dialog).toBeVisible();

      expect(await userBalance(page, 'testadmin')).toBe(before);
    });
  }

  test('Browser-Muster blockiert "1.000" bereits im Formular', async ({ page }) => {
    const dialog = await openDeposit(page, 'testadmin');
    await page.locator('#deposit-amount').fill('1.000');
    const mismatch = await page.locator('#deposit-amount').evaluate((el: HTMLInputElement) => el.validity.patternMismatch);
    expect(mismatch).toBe(true);
    await expect(dialog).toBeVisible();
  });

  test('Schnellbetrag trägt den Betrag in das Feld ein', async ({ page }) => {
    await openDeposit(page, 'testadmin');
    await page.locator('#modal dialog[open] [data-quick-amount="20"]').click();
    await expect(page.locator('#deposit-amount')).toHaveValue(/^20([,.]00)?$/);
    await page.locator('#modal dialog[open] [data-quick-amount="5"]').click();
    await expect(page.locator('#deposit-amount')).toHaveValue(/^5([,.]00)?$/);
  });
});

test.describe('Benutzerliste: Suche, Filter, Sortierung', () => {
  test('Suche und Filter schränken die Liste ein', async ({ page }) => {
    await page.goto('/admin/users');
    const rows = page.locator('#user-list tbody tr');

    await page.locator('#uf-q').fill('testkiosk');
    await expect(rows).toHaveCount(1);
    await expect(rows.first()).toContainText('testkiosk');
    await expect(page).toHaveURL(/q=testkiosk/);

    await page.locator('#uf-q').fill('');
    await page.locator('#uf-filter').selectOption({ label: 'Kiosk' });
    await expect(rows).toHaveCount(1);
    await expect(rows.first()).toContainText('testkiosk');

    await page.locator('#uf-filter').selectOption({ label: 'Alle' });
    await expect(rows.filter({ hasText: 'testadmin' })).toHaveCount(1);
  });

  test('Sortieren nach Name ändert die Reihenfolge und die URL', async ({ page }) => {
    await page.goto('/admin/users');
    await page.getByRole('button', { name: 'Nach Name sortieren' }).click();
    await expect(page).toHaveURL(/sort=name/);
    const names = await page.locator('#user-list tbody tr td:first-child').allInnerTexts();
    const sorted = [...names].sort((a, b) => a.localeCompare(b, 'de', { sensitivity: 'base' }));
    const dir = (await page.locator('#user-list th[aria-sort]').first().getAttribute('aria-sort')) ?? '';
    expect(dir).toMatch(/ascending|descending/);
    if (dir === 'ascending') expect(names.map((n) => n.trim())).toEqual(sorted.map((n) => n.trim()));
    await expect(page.locator('#user-list thead')).toContainText('Erstellt');
  });
});

test.describe('Barabend: Sammel-Einzahlung', () => {
  test('bucht die Beträge gesammelt', async ({ page }) => {
    const before = await userBalance(page, 'testadmin');
    await page.goto('/admin/deposits');

    await page.getByLabel('Betrag für Test Admin').fill('3');
    await page.locator('#bulk-note').fill('Barabend e2e');
    await page.locator('#bulk-submit').click();
    await expect(page.locator('#bulk-result')).toContainText('1 Einzahlung gebucht');
    await expect(page.locator('#bulk-result')).toContainText('3,00');
    expect(await userBalance(page, 'testadmin')).toBe(before + 300);
  });

  test('erneutes Absenden desselben Formulars (gleiche Schlüssel) bucht nicht doppelt', async ({ page }) => {
    const before = await userBalance(page, 'testadmin');
    await page.goto('/admin/deposits');
    await page.getByLabel('Betrag für Test Admin').fill('4');

    let body = '';
    let headers: Record<string, string> = {};
    await page.route('**/admin/deposits', async (route) => {
      const req = route.request();
      if (req.method() === 'POST') {
        body = req.postData() ?? '';
        headers = await req.allHeaders();
      }
      await route.continue();
    });
    await page.locator('#bulk-submit').click();
    await expect(page.locator('#bulk-result')).toContainText('1 Einzahlung gebucht');
    expect(await userBalance(page, 'testadmin')).toBe(before + 400);

    for (const h of ['host', 'content-length', 'cookie', 'connection']) delete headers[h];
    const replay = await page.request.post('/admin/deposits', { headers, data: body });
    expect(replay.status()).toBe(200);
    expect(await replay.text()).toContain('bereits gebucht');
    expect(await userBalance(page, 'testadmin')).toBe(before + 400);
  });
});

test.describe('Protokoll', () => {
  test('Einzahlung erscheint im Protokoll und ist filterbar', async ({ page }) => {
    const dialog = await openDeposit(page, 'testadmin');
    await page.locator('#deposit-amount').fill('1');
    await page.locator('#deposit-note').fill('Audit-Test');
    await page.locator('#deposit-confirm-btn').click();
    await expect(dialog).toHaveCount(0);

    await page.goto('/admin/audit');
    const rows = page.locator('#audit-list tbody tr');
    await expect(rows.filter({ hasText: 'Einzahlung' }).first()).toContainText('testadmin@example.com');

    await page.locator('#af-action').selectOption('user.deposit');
    await expect(page).toHaveURL(/action=user\.deposit/);
    const labels = await page.locator('#audit-list tbody tr td:nth-child(3)').allInnerTexts();
    expect(labels.length).toBeGreaterThan(0);
    for (const l of labels) expect(l.trim()).toBe('Einzahlung');
  });
});

test.describe('SMTP-Passwort ist write-only', () => {
  test('Passwort wird nie in die Einstellungsseite gerendert', async ({ page }) => {
    const secret = 'geheim-smtp-pw-4711';
    await page.goto('/admin/settings');
    await page.locator('#s-smtp_password').fill(secret);
    await page.locator('form[hx-post="/admin/settings"] button[type="submit"]').click();
    await expect(page.locator('#toast-zone .alert-success').last()).toBeVisible();

    const res = await page.request.get('/admin/settings');
    const html = await res.text();
    expect(html).not.toContain(secret);

    await page.reload();
    await expect(page.locator('#s-smtp_password')).toHaveValue('');
    expect(await page.content()).not.toContain(secret);

    // Clean up: remove the stored password.
    await page.locator('#s-smtp_password_clear').check();
    await page.locator('form[hx-post="/admin/settings"] button[type="submit"]').click();
    await expect(page.locator('#toast-zone .alert-success').last()).toBeVisible();
  });
});
