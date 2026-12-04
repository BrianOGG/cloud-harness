import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import './codex.css';
import './index.css';
import './App.css';
import './BrowserPreview.css';
import { ToastProvider } from './components/ui/toast';
import App from './App.tsx';

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <ToastProvider>
      <App />
    </ToastProvider>
  </StrictMode>,
);
