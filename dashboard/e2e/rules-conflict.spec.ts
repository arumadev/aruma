import { type Page } from '@playwright/test';
import { expect, open, test } from './fixtures';
import { MockDocumentsAdmin } from './mock-documents-admin';

// Two people on the same rules, in the three editors: the second publish is refused, the text
// stays, and the current rules load beside it.

const MINE = '// mine\n';

test('someone published the Realtime Database rules meanwhile', async ({ page, api, l }) => {
  await open(page, '/project/database/rules/?id=chat-app', l('قاعدة البيانات اللحظية', 'Realtime Database'));
  const editor = page.getByRole('textbox', { name: l('القواعد (JSON)', 'Rules (JSON)') });
  const theirs = '{"rules": {".read": "auth != null"}}';
  await edit(editor);
  api.database.store('chat-app').rules = theirs;
  await resolve(page, editor, l, /auth != null/);
  expect(api.database.store('chat-app').rules).toContain(MINE);
});

test('someone published the Storage rules meanwhile', async ({ page, api, l }) => {
  await open(page, '/project/storage/rules/?id=chat-app', l('التخزين السحابي', 'Cloud Storage'));
  const editor = page.getByRole('textbox', { name: l('القواعد', 'Rules'), exact: true });
  await edit(editor);
  api.storage.store('chat-app').rules = { published: true, source: '// theirs', rulesetName: 'projects/chat-app/rulesets/other' };
  await resolve(page, editor, l, /theirs/);
});

test('someone published the Document Database rules meanwhile', async ({ page, l }) => {
  const store = new MockDocumentsAdmin();
  await store.install(page);
  await open(page, '/project/documents/rules/?id=chat-app', l('قاعدة المستندات', 'Document Database'));
  const editor = page.getByRole('textbox', { name: l('القواعد', 'Rules'), exact: true });
  await edit(editor);
  store.rulesets.unshift({ id: 'other', createTime: '2026-10-18T09:00:00Z', source: '// theirs' });
  store.current = 'other';
  await resolve(page, editor, l, /theirs/);
});

type Editor = ReturnType<Page['getByRole']>;

async function edit(editor: Editor) {
  await editor.fill(MINE + (await editor.inputValue()));
}

async function resolve(page: Page, editor: Editor, l: <T>(ar: T, en: T) => T, theirs: RegExp) {
  await page.getByRole('button', { name: l('نشر', 'Publish'), exact: true }).click();
  await expect(page.getByRole('tabpanel').getByRole('alert')).toContainText(l('عدّل أحدٌ هذا أثناء تحريرك له.', 'Someone changed this while you were editing.'));
  await expect(editor).toHaveValue(/^\/\/ mine/);
  await page.getByRole('button', { name: l('تحميل القواعد الحالية', 'Load the current rules') }).click();
  await expect(editor).toHaveValue(theirs);
  await expect(page.getByRole('tabpanel').getByRole('alert')).toHaveCount(0);
  await page.getByRole('button', { name: l('التبديل إليه', 'Switch to it') }).click();
  await expect(editor).toHaveValue(/^\/\/ mine/);
  await page.getByRole('button', { name: l('نشر', 'Publish'), exact: true }).click();
  await expect(page.getByRole('status')).toContainText(l('نُشرت القواعد.', 'Rules published.'));
}
