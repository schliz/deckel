import { expect, Browser, BrowserContext, Page } from '@playwright/test';
import path from 'path';

export const BASE_URL = 'http://localhost:4181';

export function roleContext(browser: Browser, role: 'admin' | 'user' | 'kiosk'): Promise<BrowserContext> {
  return browser.newContext({
    baseURL: BASE_URL,
    storageState: path.join(__dirname, `.auth/${role}.json`),
  });
}

/** Parses the first amount like "-2,00 €" (any minus/space flavour) into cents. */
export function parseCents(text: string): number {
  const m = text.match(/([-−])?\s*(\d[\d.]*),(\d{2})/);
  if (!m) throw new Error(`no amount in: ${text}`);
  const cents = parseInt(m[2].replace(/\./g, ''), 10) * 100 + parseInt(m[3], 10);
  return m[1] ? -cents : cents;
}

/** Balance shown on the profile page of the context's user. */
export async function profileBalance(page: Page): Promise<number> {
  await page.goto('/profile');
  const cell = page.locator('div.flex.justify-between', { has: page.locator('span', { hasText: /^Guthaben$/ }) }).first();
  return parseCents(await cell.innerText());
}

/** Saves the admin settings form after applying `fill` to the loaded page. */
export async function editSettings(ctx: BrowserContext, fill: (page: Page) => Promise<void>) {
  const page = await ctx.newPage();
  await page.goto('/admin/settings');
  await fill(page);
  await page.locator('form[hx-post="/admin/settings"] button[type="submit"]').click();
  await expect(page.locator('#toast-zone .alert-success')).toBeVisible();
  await page.close();
}

export async function setLimits(
  ctx: BrowserContext,
  o: { hard?: string; enabled?: boolean; warning?: string },
) {
  await editSettings(ctx, async (page) => {
    if (o.hard !== undefined) await page.locator('input[name="hard_spending_limit"]').fill(o.hard);
    if (o.warning !== undefined) await page.locator('input[name="warning_limit"]').fill(o.warning);
    if (o.enabled !== undefined) {
      await page.locator('input[name="hard_limit_enabled"]').setChecked(o.enabled);
    }
  });
}

/** Books a deposit through the deposit dialog on /admin/users. */
export async function adminDeposit(ctx: BrowserContext, userText: string, amount: string, note = 'e2e') {
  const page = await ctx.newPage();
  await page.goto('/admin/users');
  const row = page.locator('tr', { hasText: userText }).first();
  await row.getByRole('button', { name: 'Einzahlung' }).click();
  const dialog = page.locator('#modal dialog[open]');
  await expect(dialog).toContainText('Einzahlung für');
  await page.locator('#deposit-amount').fill(amount);
  await page.locator('#deposit-note').fill(note);
  await page.locator('#deposit-confirm-btn').click();
  await expect(dialog).toHaveCount(0);
  await page.close();
}

/** Records CSP violations (console messages and securitypolicyviolation events). */
export async function watchCsp(page: Page): Promise<() => Promise<string[]>> {
  const violations: string[] = [];
  page.on('console', (m) => {
    if (/Content Security Policy|violates the following/i.test(m.text())) violations.push(m.text());
  });
  await page.addInitScript(() => {
    (window as any).__csp = [];
    document.addEventListener('securitypolicyviolation', (e) => {
      (window as any).__csp.push(`${e.violatedDirective} ${e.blockedURI}`);
    });
  });
  return async () => {
    const fromEvents = await page.evaluate(() => (window as any).__csp as string[]).catch(() => []);
    return [...violations, ...fromEvents];
  };
}

/**
 * Cancels the newest open kiosk booking of `userName` under "Letzte Buchungen"
 * (the success dialog deliberately has no undo button).
 */
export async function kioskCancelLatest(page: Page, userName: string) {
  await page.goto('/kiosk/history');
  const row = page.locator('#kiosk-history-list li.list-row', { hasText: userName })
    .filter({ has: page.locator('button', { hasText: 'Stornieren' }) }).first();
  await row.locator('button', { hasText: 'Stornieren' }).click();
  const dialog = page.locator('#modal dialog[open]');
  await dialog.locator('button.btn-error', { hasText: 'Stornieren' }).click();
  await expect(page.locator('#modal dialog[open]')).toHaveCount(0);
}
