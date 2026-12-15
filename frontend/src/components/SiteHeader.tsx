import { Link } from 'react-router';
import { SITE_NAME } from '../site';

/** The bar at the top of every page with the site name; it links to home when home is given. */
export function SiteHeader({ home }: { home?: string }) {
    return (
        <header className='border-b border-line bg-surface'>
            <div className='mx-auto flex max-w-5xl items-center px-4 py-3'>
                {home === undefined ? (
                    <span className='text-base font-semibold'>{SITE_NAME}</span>
                ) : (
                    <Link
                        to={home}
                        className='rounded text-base font-semibold text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent'
                    >
                        {SITE_NAME}
                    </Link>
                )}
            </div>
        </header>
    );
}
