import React from 'react';
import { Composition } from 'remotion';
import { Diagram, W, H } from './Diagram';

export const RemotionRoot: React.FC = () => (
  <>
    <Composition
      id="architecture"
      component={Diagram}
      durationInFrames={150}
      fps={30}
      width={W}
      height={H}
      defaultProps={{ still: false }}
    />
    <Composition
      id="architecture-still"
      component={Diagram}
      durationInFrames={1}
      fps={30}
      width={W}
      height={H}
      defaultProps={{ still: true }}
    />
  </>
);
