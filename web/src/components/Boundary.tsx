import { Component, type ErrorInfo, type ReactNode } from 'react';

/**
 * Catches a crash in one screen so the dashboard does not go black.
 *
 * ─── Why this exists ─────────────────────────────────────────────────────
 *
 * The finance screen read a field the deployed API did not have yet,
 * dereferenced undefined, and threw. React's default behaviour on an
 * uncaught render error is to unmount the entire tree — so a single missing
 * number produced a completely black page with no message, no sidebar, and
 * nothing to click.
 *
 * Black is the worst possible failure for this dashboard, because it is also
 * what a broken deploy, an expired session and a CSS mistake look like. The
 * person looking at it cannot tell which, and neither can anybody they ask.
 *
 * ─── Why the version skew that caused it is permanent ────────────────────
 *
 * This dashboard is static files copied from a laptop; the API is a container
 * image built by CI. Nothing checks that the two agree, and app.yml has a
 * `dashboard` tag specifically so the UI can be shipped on its own. A
 * dashboard newer than the API is a normal state, not an accident — so the
 * right answer is for the UI to survive it, not to promise it will not
 * happen.
 *
 * ─── Why the message names the error ─────────────────────────────────────
 *
 * Because the first question is always "is it me or is it broken", and a
 * sentence like "p.pricePerGb is undefined" answers it in one read — for the
 * person on the screen and for whoever they send the screenshot to.
 */

interface State {
  error: Error | null;
}

export class Boundary extends Component<{ children: ReactNode }, State> {
  state: State = { error: null };

  static getDerivedStateFromError(error: Error): State {
    return { error };
  }

  componentDidCatch(error: Error, info: ErrorInfo) {
    // Into the console, where a developer will look, with the component
    // stack — which is the part that says WHICH screen died.
    console.error('[netlink] a screen crashed', error, info.componentStack);
  }

  render() {
    const { error } = this.state;
    if (!error) return this.props.children;

    return (
      <div className="mx-auto mt-16 max-w-lg rounded-lg border border-danger/30 bg-[var(--tint-danger)] p-6">
        <h1 className="text-h3 font-semibold text-danger">This screen stopped working</h1>

        <p className="mt-2 text-caption text-ink-muted">
          The rest of the dashboard is fine — use the menu to go somewhere else.
          If this screen is new, the server may be older than it expects.
        </p>

        {/* dir=ltr and monospaced: it is an error message to be read back or
            pasted, not a phrase, and Arabic would mirror it. */}
        <pre
          dir="ltr"
          className="mt-4 overflow-x-auto rounded-sm bg-base p-3 text-micro text-ink-muted"
        >
          {error.message}
        </pre>

        <button
          type="button"
          onClick={() => window.location.reload()}
          className="mt-4 text-caption text-flame hover:underline"
        >
          Reload
        </button>
      </div>
    );
  }
}
