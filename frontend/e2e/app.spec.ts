import { expect, test, type Page } from '@playwright/test';

const password = process.env.E2E_PASSWORD ?? '';
const shot = (page: Page, name: string) =>
  process.env.E2E_SHOTS ? page.screenshot({ path: `${process.env.E2E_SHOTS}/${name}.png`, fullPage: true }) : Promise.resolve();

async function login(page: Page, email: string) {
  await page.goto('/');
  await page.getByLabel('Email').fill(email);
  await page.getByLabel('Password').fill(password);
  await page.getByRole('button', { name: 'Log in' }).click();
  await expect(page.getByRole('heading', { name: 'Stories' })).toBeVisible();
}

test('editor browses, asks, drafts and fact-checks', async ({ page }) => {
  await login(page, 'editor@example.com');
  await expect(page.getByText('Live', { exact: true })).toBeVisible();
  await expect(page.getByRole('main').getByRole('link', { name: /Harbour Bridge/i }).first()).toBeVisible();
  await shot(page, 'dashboard');
  await page.reload(); // The refresh cookie restores the session.
  await expect(page.getByRole('heading', { name: 'Stories' })).toBeVisible();
  await expect(page.getByRole('navigation').getByRole('link', { name: 'Sources' })).toHaveCount(0);

  await page.getByRole('navigation').getByRole('link', { name: 'Search' }).click();
  await page.getByLabel('Words or a question').fill('sodium battery factory');
  await page.getByRole('button', { name: 'Search' }).click();
  await expect(page.getByRole('link', { name: /Lumacell/ }).first()).toBeVisible();

  await page.getByRole('navigation').getByRole('link', { name: 'Ask' }).click();
  await page.getByLabel('Your question').fill('Why was the Harbour Bridge in Port Velm closed?');
  await page.keyboard.press('Enter');
  await expect(page.getByRole('list', { name: 'Sources' }).getByRole('link')).not.toHaveCount(0);
  await shot(page, 'ask');

  await page.getByRole('navigation').getByRole('link', { name: 'Dashboard' }).click();
  await page.getByRole('main').getByRole('link', { name: /Harbour Bridge/i }).first().click();
  await expect(page.getByRole('heading', { name: 'Sources' })).toBeVisible();
  await shot(page, 'story');
  await page.getByRole('button', { name: 'Write a draft' }).click();
  await page.getByLabel('Headline', { exact: true }).fill('Edited headline');
  await page.getByRole('button', { name: 'Save as new version' }).click();
  await expect(page.getByLabel('Headline', { exact: true })).toHaveValue('Edited headline');
  await expect(page.getByText('edited,').first()).toBeVisible();
  await page.getByRole('button', { name: 'Check claims' }).click();
  await expect(page.getByText('Supported').first()).toBeVisible();
  await shot(page, 'draft');
});

test('admin manages feeds and budgets', async ({ page }) => {
  await login(page, 'admin@example.com');
  await page.getByRole('navigation').getByRole('link', { name: 'Sources' }).click();
  const name = `Feed ${Date.now()}`;
  await page.getByLabel('Name').fill(name);
  await page.getByLabel('Feed URL').fill(`https://feeds.example/${Date.now()}.xml`);
  await page.getByRole('button', { name: 'Add', exact: true }).click();
  const row = page.getByRole('row', { name: new RegExp(name) });
  await row.getByRole('button', { name: 'Turn off' }).click();
  await expect(row.getByText('Off', { exact: true })).toBeVisible();
  await shot(page, 'sources');
  await page.getByRole('navigation').getByRole('link', { name: 'Costs and users' }).click();
  await expect(page.getByRole('heading', { name: 'AI costs' })).toBeVisible();
  await expect(page.getByLabel('Daily token limit of editor@example.com')).toBeVisible();
  await shot(page, 'costs');
});

test('works on a phone in dark mode', async ({ browser }) => {
  const page = await browser.newPage({ viewport: { width: 375, height: 720 }, colorScheme: 'dark' });
  await login(page, 'admin@example.com');
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(375);
  await shot(page, 'phone');
  await page.close();
});
