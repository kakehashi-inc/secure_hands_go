import { useCallback, useEffect, useRef, useState } from 'react';
import { Navigate, Outlet, useLocation, useNavigate } from 'react-router';
import { isApiError, setSessionHooks } from '../api/client';
import { invalidate, setQueryData, useQuery } from '../api/query';
import { LoadError, Skeleton } from '../components/Loading';
import { PublicShell } from '../components/PublicShell';
import { startNotifications } from '../events/notifications';
import i18n, { changeLanguage } from '../i18n/i18n';
import { isLanguage } from '../i18n/languages';
import { mustEnrollTotp } from '../lib/twoFactor';
import { SIGNED_IN } from '../site';
import { loginPath } from './nextPath';
import { ReauthDialog } from './ReauthDialog';
import { MeContext, applyTheme, endSession, fetchMe } from './session';

/** The route that a user who must change the password is kept on. */
export const PASSWORD_CHANGE_PATH = '/password/change';

/** The route that a user who must enable two-factor authentication is kept on. */
export const TWO_FACTOR_SETUP_PATH = '/two-factor/setup';

/** Loads the login page with next set to the page now shown. */
function toLogin(): void {
    endSession({ next: loginPath(window.location) });
}

/**
 * The frame of every page after login. It reads the signed-in user
 * (GET /me), answers the states of the session that the API reports (the
 * login page for an ended session, the password change, the enrollment of
 * two-factor authentication, the re-authentication dialog, a new CSRF
 * token), shows the pages in the language and theme of the user, keeps a
 * user who must change the password or enable two-factor authentication
 * on that page, and runs the change notifications.
 */
export function SessionGate() {
    if (SIGNED_IN === false) {
        return <LeaveForLogin />;
    }
    return <SignedIn />;
}

/** Loads the login page; the page had no session when it was served. */
function LeaveForLogin() {
    useEffect(toLogin, []);
    return null;
}

function SignedIn() {
    const navigate = useNavigate();
    const location = useLocation();
    const waiting = useRef<((ok: boolean) => void)[]>([]);
    const [reauthOpen, setReauthOpen] = useState(false);

    const requestReauth = useCallback(
        () =>
            new Promise<boolean>(resolve => {
                waiting.current.push(resolve);
                setReauthOpen(true);
            }),
        []
    );
    const finishReauth = useCallback((ok: boolean) => {
        const list = waiting.current;
        waiting.current = [];
        setReauthOpen(false);
        for (const resolve of list) {
            resolve(ok);
        }
    }, []);

    // Declared before the read of /me so that its answer finds the hooks.
    useEffect(() => {
        setSessionHooks({
            reauth: requestReauth,
            async refreshCsrf() {
                try {
                    setQueryData('me', await fetchMe());
                    return true;
                } catch {
                    return false;
                }
            },
            unauthenticated: toLogin,
            passwordChange() {
                invalidate('me');
                void navigate(PASSWORD_CHANGE_PATH, { replace: true });
            },
            totpEnrollment() {
                invalidate('me');
                void navigate(TWO_FACTOR_SETUP_PATH, { replace: true });
            },
        });
        return () => setSessionHooks({});
    }, [navigate, requestReauth]);

    const { data: me, error, refetch } = useQuery('me', fetchMe);

    const language = me?.language;
    const theme = me?.theme;
    useEffect(() => {
        if (language !== undefined && isLanguage(language) && language !== i18n.language) {
            void changeLanguage(language);
        }
    }, [language]);
    useEffect(() => {
        if (theme !== undefined) {
            applyTheme(theme);
        }
    }, [theme]);

    const active = me !== undefined && !me.must_change_password && !mustEnrollTotp(me);
    useEffect(() => {
        if (active) {
            return startNotifications(() => endSession());
        }
    }, [active]);

    if (me === undefined) {
        if (error !== undefined && !isApiError(error, 'unauthenticated')) {
            return (
                <PublicShell>
                    <LoadError error={error} retry={refetch} />
                </PublicShell>
            );
        }
        return error === undefined ? (
            <PublicShell>
                <Skeleton />
            </PublicShell>
        ) : null;
    }
    if (me.must_change_password && location.pathname !== PASSWORD_CHANGE_PATH) {
        return <Navigate to={PASSWORD_CHANGE_PATH} replace />;
    }
    if (mustEnrollTotp(me) && location.pathname !== TWO_FACTOR_SETUP_PATH) {
        return <Navigate to={TWO_FACTOR_SETUP_PATH} replace />;
    }
    return (
        <MeContext value={me}>
            <Outlet />
            <ReauthDialog open={reauthOpen} totp={me.totp_enabled} onDone={finishReauth} />
        </MeContext>
    );
}
