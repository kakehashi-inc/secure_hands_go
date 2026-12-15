import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import '../scss/tailwind.css';
import '../scss/app.scss';
import App from './App';
import { startI18n } from './i18n/i18n';

// boot/theme.js shows the message for unsupported browsers when this is
// missing at the load event; it is set before anything is awaited.
document.documentElement.dataset.app = 'booting';

async function start(): Promise<void> {
    await startI18n();
    const container = document.getElementById('root');
    if (container === null) {
        throw new Error('index.html has no #root');
    }
    createRoot(container).render(
        <StrictMode>
            <App />
        </StrictMode>
    );
    document.documentElement.dataset.app = 'ready';
}

void start();
