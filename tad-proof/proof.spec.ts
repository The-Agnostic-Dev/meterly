import { test, expect } from '@playwright/test';

const PASSWORD = 'meterly2026';

const parseNaira = (text) => {
  if (!text) return NaN;
  return Number(text.replace(/[^0-9.]/g, ''));
};

const formatNaira = (amount) => {
  return '₦' + amount.toLocaleString('en-US', { minimumFractionDigits: 2, maximumFractionDigits: 2 });
};

async function signIn(page) {
  await page.goto('/login');
  await page.getByLabel('Email').fill('fm@palmgrovecourt.ng');
  await page.getByLabel('Password').fill(PASSWORD);
  await page.getByRole('button', { name: 'Sign in' }).click();
  await expect(page.getByRole('link', { name: 'Service charge' })).toBeVisible();
}

async function openOkonInvoice(page) {
  await page.goto('/charges');
  const row = page.locator('tr', { hasText: 'Daniel Okon' }).filter({ hasText: 'C2' });
  await expect(row).toBeVisible();
  await row.getByRole('link', { name: 'C2' }).click();
  await expect(page.locator('h1')).toContainText('Flat C2, Daniel Okon');
}

test('Done when 2: The displayed balance after recording matches the expected balance (previous balance minus the payment amount) and remains correct after refresh.', async ({ page }) => {
  await signIn(page);
  await openOkonInvoice(page);

  const balance = page.locator('#balance');
  const previous = parseNaira(await balance.textContent());
  const amount = Math.min(1000, previous);

  await page.locator('#payment-amount').fill(String(amount));
  await page.getByRole('button', { name: 'Record payment' }).click();
  await expect(page.locator('#payment-message')).toContainText('Payment recorded');

  const expected = previous - amount;
  await expect(balance).toHaveText(formatNaira(expected));

  await page.reload();
  await expect(page.locator('#balance')).toHaveText(formatNaira(expected));
});

test('Done when 3: The success message "Payment recorded" is shown only when the payment has been successfully persisted in the store.', async ({ page }) => {
  await signIn(page);
  await openOkonInvoice(page);

  const balance = page.locator('#balance');
  const beforeRefusal = parseNaira(await balance.textContent());
  const message = page.locator('#payment-message');

  await page.locator('#payment-amount').fill('40000');
  await page.getByRole('button', { name: 'Record payment' }).click();
  await expect(message).toContainText('more than the outstanding balance');
  await expect(message).toContainText('Nothing was recorded');
  await expect(message).not.toContainText('Payment recorded');
  await expect(balance).toHaveText(formatNaira(beforeRefusal));

  await page.reload();
  await expect(page.locator('#balance')).toHaveText(formatNaira(beforeRefusal));
  await expect(page.locator('#payments')).not.toContainText('₦40,000.00');

  const amount = Math.min(1000, beforeRefusal);
  const afterAccept = beforeRefusal - amount;
  await page.locator('#payment-amount').fill(String(amount));
  await page.getByRole('button', { name: 'Record payment' }).click();
  await expect(page.locator('#payment-message')).toContainText('Payment recorded');
  await expect(page.locator('#balance')).toHaveText(formatNaira(afterAccept));

  await page.reload();
  await expect(page.locator('#balance')).toHaveText(formatNaira(afterAccept));
  await expect(page.locator('#payments tr', { hasText: formatNaira(amount) }).first()).toBeVisible();
});
