import { BrowserRouter, Navigate, Route, Routes } from 'react-router';
import { BASE_PATH } from './basePath';
import { AppShell } from './components/AppShell';
import { PublicShell } from './components/PublicShell';
import { FilesPage } from './pages/files/FilesPage';
import { LoginPage } from './pages/login/LoginPage';
import { NotFoundPage } from './pages/notfound/NotFoundPage';
import { SharePage } from './pages/share/SharePage';

// The routes of the web interface under the base path. The server answers
// every one of them with index.html, so they also work on a full reload.
export default function App() {
    return (
        <BrowserRouter basename={BASE_PATH || '/'}>
            <Routes>
                <Route element={<PublicShell />}>
                    <Route path='login' element={<LoginPage />} />
                    <Route path='s/:token' element={<SharePage />} />
                </Route>
                <Route element={<AppShell />}>
                    <Route index element={<Navigate to='/files' replace />} />
                    <Route path='files' element={<FilesPage />} />
                </Route>
                <Route element={<PublicShell />}>
                    <Route path='*' element={<NotFoundPage />} />
                </Route>
            </Routes>
        </BrowserRouter>
    );
}
