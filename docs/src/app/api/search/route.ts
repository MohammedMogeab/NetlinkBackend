import { source } from '@/lib/source';
import { createFromSource } from 'fumadocs-core/search/server';

/**
 * The search index, built once and shipped as a file.
 *
 * `staticGET` takes no request, so unlike the normal `GET` it survives
 * `output: 'export'` — Next can call it at build time and write the result to
 * disk. The browser downloads that file and searches locally, which is why
 * these docs need no server at all.
 *
 * The client has to be told where it is: basePath puts the file at
 * /docs/api/search, not the client default of /api/search. See
 * src/app/layout.tsx.
 */
export const revalidate = false;

export const { staticGET: GET } = createFromSource(source);
