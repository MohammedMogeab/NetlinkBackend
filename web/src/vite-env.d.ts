/// <reference types="vite/client" />

// Without this, `import.meta.glob` — which the guide uses to find its markdown
// files — is not known to TypeScript and the build fails with
// "Property 'glob' does not exist on type 'ImportMeta'".
//
// Vite normally scaffolds this file. This project was written by hand and never
// needed it until the guide, because nothing else used a Vite-specific feature
// of import.meta.
