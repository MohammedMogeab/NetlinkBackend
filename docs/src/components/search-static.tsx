'use client';

import { useStaticSearch } from 'fumadocs-core/search/client/orama-static';
import {
  SearchDialog,
  SearchDialogClose,
  SearchDialogContent,
  SearchDialogHeader,
  SearchDialogIcon,
  SearchDialogInput,
  SearchDialogList,
  SearchDialogOverlay,
} from 'fumadocs-ui/components/dialog/search';
import type { SharedProps } from 'fumadocs-ui/contexts/search';

/**
 * Search with no server.
 *
 * fumadocs-ui ships dialogs for a live API, Algolia and Orama Cloud, but not
 * for a static index — so this is the default dialog with one line changed:
 * useFetchSearch, which queries an endpoint per keystroke, becomes
 * useStaticSearch, which downloads the index once and searches it in the
 * browser.
 *
 * That is what lets these docs be a folder of files on the same host as the
 * brochure, with nothing running. See next.config.mjs.
 *
 * `from` must carry the basePath. The client's default is /api/search, which
 * under basePath '/docs' is a 404 — and a 404 here fails quietly, as a search
 * box that simply never returns anything.
 */
export default function StaticSearchDialog(props: SharedProps) {
  const search = useStaticSearch({ from: '/docs/api/search' });

  return (
    <SearchDialog {...search} {...props}>
      <SearchDialogOverlay />
      <SearchDialogContent>
        <SearchDialogHeader>
          <SearchDialogIcon />
          <SearchDialogInput />
          <SearchDialogClose />
        </SearchDialogHeader>
        <SearchDialogList />
      </SearchDialogContent>
    </SearchDialog>
  );
}
