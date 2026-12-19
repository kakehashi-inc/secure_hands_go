import { BrowserRouter, Navigate, Route, Routes } from 'react-router';
import { BASE_PATH } from './basePath';
import { AppShell } from './components/AppShell';
import { PublicShell } from './components/PublicShell';
import { ToastProvider } from './components/Toast';
import { AccountLayout } from './pages/account/AccountLayout';
import { AccountPage } from './pages/account/AccountPage';
import { SessionsPage } from './pages/account/SessionsPage';
import { E2EKeyPage } from './pages/account/E2EKeyPage';
import { AccessPage } from './pages/account/AccessPage';
import { GroupCreateDialog } from './pages/admin/groups/GroupCreateDialog';
import { GroupDetailPage } from './pages/admin/groups/GroupDetailPage';
import { GroupsPage } from './pages/admin/groups/GroupsPage';
import { LogsPage } from './pages/admin/logs/LogsPage';
import { PrivacyRequestPage } from './pages/admin/logs/PrivacyRequestPage';
import { SettingsPage } from './pages/admin/settings/SettingsPage';
import { StatusPage } from './pages/admin/status/StatusPage';
import { UserCreateDialog } from './pages/admin/users/UserCreateDialog';
import { UserDetailPage } from './pages/admin/users/UserDetailPage';
import { UsersPage } from './pages/admin/users/UsersPage';
import { ApiKeysPage } from './pages/apikeys/ApiKeysPage';
import { FileDetailDialog } from './pages/files/FileDetailDialog';
import { FilesPage } from './pages/files/FilesPage';
import { LegalPage } from './pages/legal/LegalPage';
import { LoginPage } from './pages/login/LoginPage';
import { NotFoundPage } from './pages/notfound/NotFoundPage';
import { PasswordChangePage } from './pages/password/PasswordChangePage';
import { PasswordForgotPage } from './pages/password/PasswordForgotPage';
import { PasswordResetPage } from './pages/password/PasswordResetPage';
import { RequestDetailPage } from './pages/requests/RequestDetailPage';
import { EditRequestDialog, NewRequestDialog } from './pages/requests/RequestFormDialog';
import { RequestsPage } from './pages/requests/RequestsPage';
import { SharePage } from './pages/share/SharePage';
import { TwoFactorSetupPage } from './pages/twofactor/TwoFactorSetupPage';
import { RequestUploadPage } from './pages/upload/RequestUploadPage';
import { RequireAdmin, RequireLogsAccess } from './session/RequireAdmin';
import { SessionGate } from './session/SessionGate';
import { SIGNED_IN } from './site';

// The routes of the web interface under the base path. The server answers
// every one of them with index.html, so they also work on a full reload. A
// path that no page matches shows the not-found page in the frame of the
// signed-in pages when the page was served with a session, and in the
// public frame otherwise.
export default function App() {
    return (
        <BrowserRouter basename={BASE_PATH || '/'}>
            <ToastProvider>
                <Routes>
                    <Route element={<PublicShell />}>
                        <Route path='login' element={<LoginPage />} />
                        <Route path='password/forgot' element={<PasswordForgotPage />} />
                        <Route path='password/reset' element={<PasswordResetPage />} />
                        <Route path='s/:token' element={<SharePage />} />
                        <Route path='r/:token' element={<RequestUploadPage />} />
                        <Route path='legal' element={<LegalPage />} />
                    </Route>
                    <Route element={<SessionGate />}>
                        <Route path='password/change' element={<PasswordChangePage />} />
                        <Route path='two-factor/setup' element={<TwoFactorSetupPage />} />
                        <Route element={<AppShell />}>
                            <Route index element={<Navigate to='/files' replace />} />
                            <Route path='files' element={<FilesPage />}>
                                <Route path=':fileId' element={<FileDetailDialog />} />
                            </Route>
                            <Route path='requests' element={<RequestsPage />}>
                                <Route path='new' element={<NewRequestDialog />} />
                            </Route>
                            <Route path='requests/:requestId' element={<RequestDetailPage />}>
                                <Route path='edit' element={<EditRequestDialog />} />
                            </Route>
                            <Route path='api-keys' element={<ApiKeysPage />} />
                            <Route path='account' element={<AccountLayout />}>
                                <Route index element={<AccountPage />} />
                                <Route path='sessions' element={<SessionsPage />} />
                                <Route path='e2e' element={<E2EKeyPage />} />
                                <Route path='access' element={<AccessPage />} />
                            </Route>
                            <Route path='admin' element={<RequireAdmin />}>
                                <Route index element={<Navigate to='/admin/users' replace />} />
                                <Route path='users' element={<UsersPage />}>
                                    <Route path='new' element={<UserCreateDialog />} />
                                </Route>
                                <Route path='users/:userId/:tab?' element={<UserDetailPage />} />
                                <Route path='groups' element={<GroupsPage />}>
                                    <Route path='new' element={<GroupCreateDialog />} />
                                </Route>
                                <Route path='groups/:groupId' element={<GroupDetailPage />} />
                                <Route path='settings' element={<Navigate to='/admin/settings/general' replace />} />
                                <Route path='settings/:section' element={<SettingsPage />} />
                                <Route path='status' element={<StatusPage />} />
                            </Route>
                            <Route element={<RequireLogsAccess />}>
                                <Route path='admin/logs' element={<LogsPage />} />
                                <Route path='admin/logs/privacy' element={<PrivacyRequestPage />} />
                            </Route>
                            {SIGNED_IN !== false && <Route path='*' element={<NotFoundPage />} />}
                        </Route>
                    </Route>
                    {SIGNED_IN === false && (
                        <Route element={<PublicShell />}>
                            <Route path='*' element={<NotFoundPage />} />
                        </Route>
                    )}
                </Routes>
            </ToastProvider>
        </BrowserRouter>
    );
}
