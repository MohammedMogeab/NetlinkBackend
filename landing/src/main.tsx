import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { BrowserRouter } from 'react-router-dom';

import './index.css';
import App from './App';

const root = document.getElementById('root');
if (!root) throw new Error('no #root — index.html and main.tsx disagree');

createRoot(root).render(
  <StrictMode>
    {/* BrowserRouter, not HashRouter: these URLs are shared and indexed, and
        netlinks.dev/operators reads as a real page while /#/operators does not.
        It works because the vhost falls back to index.html for any path. */}
    <BrowserRouter>
      <App />
    </BrowserRouter>
  </StrictMode>,
);
