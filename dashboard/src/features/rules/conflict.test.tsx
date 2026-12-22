import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { RulesScreen as DatabaseRules } from '@/features/database/RulesScreen';
import { RulesScreen as DocumentsRules } from '@/features/documents/rules/RulesScreen';
import { RulesScreen as StorageRules } from '@/features/storage/RulesScreen';
import { json, renderInProject, stubApi } from '@/test/render';

const P = '/console/v1/projects/chat-app';
const STALE = 'عدّل أحدٌ هذا أثناء تحريرك له. أعد التحميل ثم حاول مجددًا.';

/** The published rules, which the test changes as another person would. */
type Server = { text: string; version: string };

const sourceRoutes = (path: string, server: Server, bodies: unknown[]) => ({
  [`GET ${P}/${path}/rules`]: () => json(200, { published: server.version !== '', source: server.text, rulesetName: server.version }),
  [`PUT ${P}/${path}/rules`]: (init: RequestInit) => {
    const body = JSON.parse(String(init.body)) as { source: string; rulesetName?: string };
    bodies.push(body);
    if (body.rulesetName !== server.version) return aborted();
    Object.assign(server, { text: body.source, version: `${server.version}+` });
    return json(200, { published: true, source: server.text, rulesetName: server.version, issues: [] });
  },
  [`POST ${P}/${path}/rules:validate`]: () => json(200, { valid: true, issues: [] }),
  [`GET ${P}/${path}/rulesets`]: () => json(200, { rulesets: [] }),
});

const aborted = () => json(409, { error: { code: 409, status: 'ABORTED', message: 'The rules were published again since they were read.' } });

const editors = [
  {
    name: 'Realtime Database',
    screen: <DatabaseRules />,
    label: 'القواعد (JSON)',
    sent: (text: string, version: string) => ({ rules: text, etag: version }),
    routes: (server: Server, bodies: unknown[]) => ({
      [`GET ${P}/database/rules`]: () => json(200, { rules: server.text, etag: server.version }),
      [`PUT ${P}/database/rules`]: (init: RequestInit) => {
        const body = JSON.parse(String(init.body)) as { rules: string; etag?: string };
        bodies.push(body);
        if (body.etag !== server.version) return aborted();
        Object.assign(server, { text: body.rules, version: `${server.version}+` });
        return json(200, { rules: server.text, etag: server.version });
      },
    }),
  },
  {
    name: 'Storage',
    screen: <StorageRules />,
    label: 'القواعد',
    sent: (text: string, version: string) => ({ source: text, rulesetName: version }),
    routes: (server: Server, bodies: unknown[]) => sourceRoutes('storage', server, bodies),
  },
  {
    name: 'Document Database',
    screen: <DocumentsRules />,
    label: 'القواعد',
    sent: (text: string, version: string) => ({ source: text, rulesetName: version }),
    routes: (server: Server, bodies: unknown[]) => sourceRoutes('documents', server, bodies),
  },
];

afterEach(() => {
  vi.unstubAllGlobals();
});

describe.each(editors)('the $name rules editor, when someone published meanwhile', ({ screen: ui, label, sent, routes }) => {
  const publish = () => userEvent.click(screen.getByRole('button', { name: 'نشر' }));
  const editor = () => screen.findByRole('textbox', { name: label });

  it('publishes nothing, keeps the text, and switches between it and the current rules', async () => {
    const server = { text: 'first', version: 'v1' };
    const bodies: unknown[] = [];
    stubApi(routes(server, bodies));
    renderInProject(ui);
    await userEvent.clear(await editor());
    await userEvent.type(await editor(), 'mine');

    Object.assign(server, { text: 'theirs', version: 'v2' });
    await publish();
    expect(await screen.findByText(STALE)).toBeInTheDocument();
    expect(bodies).toEqual([sent('mine', 'v1')]);
    expect(server.text).toBe('theirs');
    expect(await editor()).toHaveValue('mine');

    // Trying again does not help until the current rules are loaded, which keeps the text.
    await userEvent.click(screen.getByRole('button', { name: 'تحميل القواعد الحالية' }));
    await waitFor(async () => expect(await editor()).toHaveValue('theirs'));
    expect(screen.queryByText(STALE)).not.toBeInTheDocument();

    // What was typed over the current rules is kept in turn.
    await userEvent.type(await editor(), ' too');
    await userEvent.click(screen.getByRole('button', { name: 'التبديل إليه' }));
    expect(await editor()).toHaveValue('mine');
    await userEvent.click(screen.getByRole('button', { name: 'التبديل إليه' }));
    expect(await editor()).toHaveValue('theirs too');

    await publish();
    await waitFor(() => expect(server.text).toBe('theirs too'));
    expect(bodies[1]).toEqual(sent('theirs too', 'v2'));
    await waitFor(() => expect(screen.queryByText('نصّك غير المنشور محفوظ')).not.toBeInTheDocument());

    // The next publish names the rules the last one made.
    await userEvent.type(await editor(), '!');
    await publish();
    await waitFor(() => expect(bodies[2]).toEqual(sent('theirs too!', 'v2+')));
  });

  it('keeps the text when the current rules cannot be loaded', async () => {
    const server = { text: 'first', version: 'v1' };
    const table: Parameters<typeof stubApi>[0] = routes(server, []);
    stubApi(table);
    renderInProject(ui);
    await userEvent.type(await editor(), ' mine');
    server.version = 'v2';
    await publish();
    for (const route of Object.keys(table)) if (route.endsWith('/rules') && route.startsWith('GET')) delete table[route];
    await userEvent.click(await screen.findByRole('button', { name: 'تحميل القواعد الحالية' }));
    expect(await screen.findByText('غير موجود. ربما حُذف، أو ليس لديك وصول إليه.')).toBeInTheDocument();
    expect(await editor()).toHaveValue('first mine');
    expect(screen.getByText(STALE)).toBeInTheDocument();
  });
});
