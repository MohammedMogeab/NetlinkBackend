# Diagrams

The architecture diagram in the root README, as a Remotion composition — React
that renders to a frame or a film rather than a drawing somebody has to redraw.

```bash
npm install
npm run still     # out/architecture.png   1600x846, the high-resolution still
npm run gif       # out/architecture.gif   ~0.5 MB, the animated version
npm run studio    # a browser, with a timeline, for changing it
```

Then copy the results to `.github/assets/`.

## Why it is code

A diagram drawn by hand is accurate on the day it is drawn. This one is a list
of nodes and edges in `src/Diagram.tsx`: adding a service is a line, and the
layout, the routing and the animation follow. The seed is fixed, so a rebuild
with no changes produces the same bytes.

## What the composition says

`nodes` carries an `ours` flag — true for code in these repositories, false for
software we run. It is the only thing that decides whether a card is lit or
dim, so the diagram cannot quietly start claiming credit for FreeRADIUS or
PostgreSQL.

`edges` are orthogonal paths with rounded corners. The three marked `hero` are
the path a login takes, drawn in flame and animated with packets; everything
else is hairline. One `dim` edge is out-of-band management, dashed because it
is not traffic.

Icons are drawn in `src/icons.tsx` on one 24-unit grid at one stroke weight. A
diagram made of mixed icon sets reads as clip art no matter how good the
layout is.
