import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import './codex.css';
import './index.css';
import './App.css';
import './BrowserPreview.css';
import './ComposerContext.css';
import './ProjectMemory.css';
import './SkillInput.css';
import './Select.css';
import './WorkspacePicker.css';
import './SkillSettings.css';
import './ExtensionDiscovery.css';
import './RunChanges.css';
import './SessionWorkspace.css';
import './tasks/tasks.css';
import './controls.css';
import './FollowUpPanel.css';
import './WorkModeSelector.css';
import './GoalMode.css';
import App from './App.tsx';

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <App />
  </StrictMode>,
);
