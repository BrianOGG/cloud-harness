import { Component, StrictMode, type ReactNode } from 'react';
import { createRoot } from 'react-dom/client';
import './codex.css';
import './index.css';
import './App.css';
import './BrowserPreview.css';
import './RemoteAccess.css';
import { ToastProvider } from './components/ui/toast';
import { ContextMenuRegistryProvider } from './ContextMenuRegistry';
import App from './App.tsx';
import { restoreClientToken } from './credentials';

class AppBoundary extends Component<{ children: ReactNode }> {
  state = { failed: false };

  static getDerivedStateFromError() { return { failed: true }; }

  render() {
    if (!this.state.failed) return this.props.children;
    return <main className="load-failure" role="alert">
      <h1>无法显示工作区</h1>
      <p>请检查网络连接，然后重新加载页面。</p>
      <button type="button" onClick={() => window.location.reload()}>重新加载</button>
    </main>;
  }
}

await restoreClientToken();
createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <AppBoundary><ToastProvider>
      <ContextMenuRegistryProvider>
        <App />
      </ContextMenuRegistryProvider>
    </ToastProvider></AppBoundary>
  </StrictMode>,
);
