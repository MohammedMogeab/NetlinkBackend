/**
 * Which permission opens which screen.
 *
 * ─── Why this is one object and not two lists ────────────────────────────
 *
 * Two places need this answer: the sidebar, to decide whether to draw a link,
 * and the router, to decide whether to render the page. Written twice they
 * drift — and the drift is invisible, because each half is individually
 * plausible. A sidebar that hides الفواتير while /statements renders fine
 * looks like a missing link; a sidebar that shows it while the page refuses
 * looks like broken access. Neither reads as "two lists disagree".
 *
 * So both import this. Detail screens take their parent's key: somebody who
 * may see the router list may see one router, and a separate key for the
 * detail page would be one more thing to forget to grant.
 *
 * ─── These are read keys ─────────────────────────────────────────────────
 *
 * Opening a screen is reading it. What the buttons inside it do is a separate
 * question, asked with can() at each button — a person may hold sites.read
 * and not sites.write, and should see the list with no "new site" button
 * rather than no list at all.
 *
 * Notifications is the exception and has no read key, because there is
 * nothing to read there — only something to send.
 */
export const SCREENS = {
  '/routers': 'routers.read',
  '/routers/:id': 'routers.read',
  '/sites': 'sites.read',
  '/operators': 'operators.read',
  '/operators/:id': 'operators.read',
  '/applications': 'applications.read',
  '/customers': 'users.read',
  '/customers/:id': 'users.read',
  '/support': 'support.read',
  '/notifications': 'notifications.send',
  '/finance': 'finance.read',
  '/statements': 'statements.read',
  '/packages': 'packages.read',
} as const;

export type Screen = keyof typeof SCREENS;
