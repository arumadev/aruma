'use client';

import { useState } from 'react';
import { useTranslations } from 'use-intl';
import { Banner } from '@/components/ui/Banner';
import { Button } from '@/components/ui/Button';
import { ApiError } from '@/lib/api/client';
import { useErrorText } from '@/lib/errors';
import type { Resource } from '@/lib/hooks/useResource';

// What the three rules editors do when someone published while they were open: the server
// refuses the publish (ABORTED), the text stays in the editor, and loading the current rules
// puts it aside instead of dropping it.

export interface KeptText {
  /** The text put aside, or null. */
  text: string | null;
  /** Grows with every load, for the editor's key: it starts again from the rules loaded. */
  revision: number;
  /** Reads the published rules into the editor and keeps `text`, what the editor held. */
  loadCurrent: (text: string) => Promise<void>;
  keep: (text: string | null) => void;
}

/** The text an editor of `project`'s rules puts aside. `load` reads the published rules. */
export function useKeptText<T>(project: string, rules: Resource<T>, load: () => Promise<T>): KeptText {
  const [kept, setKept] = useState<{ project: string; text: string | null; revision: number }>({ project, text: null, revision: 0 });
  const keep = (text: string | null, loaded = 0) => setKept((k) => ({ project, text, revision: k.revision + loaded }));
  return {
    text: kept.project === project ? kept.text : null,
    revision: kept.revision,
    loadCurrent: async (text) => {
      const current = await load();
      keep(text, 1);
      rules.setData(current);
    },
    keep: (text) => keep(text),
  };
}

/** Why the last publish or check failed; for a conflict, with the way to the current rules. */
export function RulesError({ error, onLoadCurrent }: { error: unknown; onLoadCurrent: () => Promise<void> }) {
  const t = useTranslations('rulesConflict');
  const errorText = useErrorText();
  const [loading, setLoading] = useState(false);
  const [loadError, setLoadError] = useState<unknown>(null);
  if (!error) return null;
  if (!(error instanceof ApiError && error.status === 'ABORTED')) return <Banner tone="error">{errorText.message(error)}</Banner>;

  async function load() {
    setLoading(true);
    setLoadError(null);
    try {
      await onLoadCurrent();
    } catch (err) {
      setLoadError(err);
      setLoading(false);
    }
  }

  return (
    <>
      <Banner
        tone="error"
        title={errorText.message(error)}
        action={
          <Button variant="text" isPending={loading} onPress={() => void load()}>
            {t('loadCurrent')}
          </Button>
        }
      >
        {t('notPublished')}
      </Banner>
      {Boolean(loadError) && <Banner tone="error">{errorText.message(loadError)}</Banner>}
    </>
  );
}

/** Says a text is kept aside, and switches the editor to it; what the editor holds is kept in turn when it was edited. */
export function KeptTextBanner({ kept, text, edited, onSwitch }: { kept: KeptText; text: string; edited: boolean; onSwitch: (text: string) => void }) {
  const t = useTranslations('rulesConflict');
  const aside = kept.text;
  if (aside === null || aside === text) return null;
  return (
    <Banner
      tone="info"
      title={t('keptTitle')}
      action={
        <Button
          variant="text"
          onPress={() => {
            kept.keep(edited ? text : null);
            onSwitch(aside);
          }}
        >
          {t('switch')}
        </Button>
      }
    >
      {t('keptBody')}
    </Banner>
  );
}
