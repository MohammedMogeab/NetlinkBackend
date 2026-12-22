/// <reference types="vite/client" />

// Vite's client types, which declare `import.meta.env`.
//
// This file is the Vite convention and was simply never needed here, because
// nothing in src/ read an environment variable until the open-source section
// gained a preview flag. Without it `tsc -b` fails with
// "Property 'env' does not exist on type 'ImportMeta'" — at build time only,
// since `vite dev` does not type-check.

interface ImportMetaEnv {
  /**
   * Set to '1' to render the "Built in the open" section locally without
   * flipping SOURCE_IS_PUBLIC. See src/sections/OpenSource.tsx.
   *
   *   VITE_PREVIEW_OPEN_SOURCE=1 npm run dev
   *
   * Unset in a production build, which is the point: the section stays hidden
   * until the repository is genuinely public.
   */
  readonly VITE_PREVIEW_OPEN_SOURCE?: string;
}

interface ImportMeta {
  readonly env: ImportMetaEnv;
}
