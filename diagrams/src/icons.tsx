import React from 'react';

/**
 * Line icons, drawn rather than imported, so every one shares a stroke weight,
 * a corner radius and a 24-unit grid. A diagram made of mixed icon sets reads
 * as clip art no matter how good the layout is.
 */

const S = {
  fill: 'none',
  strokeWidth: 1.6,
  strokeLinecap: 'round' as const,
  strokeLinejoin: 'round' as const,
};

type P = { size?: number; color?: string };

const Svg: React.FC<React.PropsWithChildren<P>> = ({ size = 24, color = '#fff', children }) => (
  <svg width={size} height={size} viewBox="0 0 24 24" stroke={color} {...S}>
    {children}
  </svg>
);

export const PhoneIcon: React.FC<P> = (p) => (
  <Svg {...p}>
    <rect x="6.5" y="2.5" width="11" height="19" rx="2.6" />
    <path d="M10.4 5.2h3.2" />
    <circle cx="12" cy="18.4" r="0.9" />
  </Svg>
);

export const LaptopIcon: React.FC<P> = (p) => (
  <Svg {...p}>
    <rect x="3.5" y="5" width="17" height="11" rx="1.8" />
    <path d="M2 19.2h20" />
  </Svg>
);

export const DashboardIcon: React.FC<P> = (p) => (
  <Svg {...p}>
    <rect x="3" y="3.5" width="18" height="17" rx="2.2" />
    <path d="M3 9h18M9 9v11.5" />
  </Svg>
);

/** A router: a flat box with antennae and a link light. */
export const RouterIcon: React.FC<P> = (p) => (
  <Svg {...p}>
    <rect x="2.6" y="13" width="18.8" height="7" rx="2" />
    <path d="M7 9.5 9.2 13M17 9.5 14.8 13" />
    <path d="M5.2 6.6a6.5 6.5 0 0 1 4.6-1.9M18.8 6.6a6.5 6.5 0 0 0-4.6-1.9" />
    <circle cx="6.6" cy="16.5" r="0.85" />
    <path d="M10 16.5h7.4" />
  </Svg>
);

/** A protocol shield — FreeRADIUS sits between the router and the decision. */
export const ShieldIcon: React.FC<P> = (p) => (
  <Svg {...p}>
    <path d="M12 2.8 20 6v5.6c0 4.6-3.3 8.3-8 9.6-4.7-1.3-8-5-8-9.6V6z" />
    <path d="m8.9 12.1 2.1 2.1 4.1-4.3" />
  </Svg>
);

/** A service: stacked rack units. */
export const ServiceIcon: React.FC<P> = (p) => (
  <Svg {...p}>
    <rect x="3" y="3.4" width="18" height="7" rx="1.8" />
    <rect x="3" y="13.6" width="18" height="7" rx="1.8" />
    <path d="M6.6 6.9h.01M6.6 17.1h.01" />
  </Svg>
);

export const DatabaseIcon: React.FC<P> = (p) => (
  <Svg {...p}>
    <ellipse cx="12" cy="5.6" rx="7.8" ry="3.1" />
    <path d="M4.2 5.6v12.8c0 1.7 3.5 3.1 7.8 3.1s7.8-1.4 7.8-3.1V5.6" />
    <path d="M4.2 12c0 1.7 3.5 3.1 7.8 3.1s7.8-1.4 7.8-3.1" />
  </Svg>
);

export const KeyIcon: React.FC<P> = (p) => (
  <Svg {...p}>
    <circle cx="8" cy="12" r="4.2" />
    <path d="M12.2 12H21M18.2 12v3.1M15.3 12v2.1" />
  </Svg>
);
