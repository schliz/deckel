import { test, expect, request } from '@playwright/test';

// Direct access to the app port must not allow identity spoofing: without the
// proxy secret (X-Proxy-Auth) forwarded headers are never trusted.
const APP_URL = 'http://localhost:8080';

test.describe('Proxy-Secret', () => {
  test('gefälschte Forward-Header ohne X-Proxy-Auth werden abgewiesen (401)', async () => {
    const ctx = await request.newContext({ baseURL: APP_URL });
    for (const url of ['/', '/admin/users', '/admin/settings']) {
      const res = await ctx.get(url, {
        headers: {
          'X-Forwarded-Email': 'testadmin@example.com',
          'X-Forwarded-Groups': 'role:admin',
          'X-Forwarded-User': 'spoofed',
        },
        maxRedirects: 0,
      });
      expect(res.status(), url).toBe(401);
    }
    await ctx.dispose();
  });

  test('falsches X-Proxy-Auth wird abgewiesen (401)', async () => {
    const ctx = await request.newContext({ baseURL: APP_URL });
    const res = await ctx.get('/admin/users', {
      headers: {
        'X-Proxy-Auth': 'wrong-secret',
        'X-Forwarded-Email': 'testadmin@example.com',
        'X-Forwarded-Groups': 'role:admin',
      },
      maxRedirects: 0,
    });
    expect(res.status()).toBe(401);
    await ctx.dispose();
  });
});
