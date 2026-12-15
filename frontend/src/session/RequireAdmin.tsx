import { Outlet } from 'react-router';
import { Forbidden } from '../components/Forbidden';
import { isAdmin, useMe } from './session';

/** Shows the matched route to administrators and the forbidden page to others. */
export function RequireAdmin() {
    const me = useMe();
    return isAdmin(me) ? <Outlet /> : <Forbidden />;
}
