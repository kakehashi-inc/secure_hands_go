/** The heights of the logo: in the bar of the pages after login, and in the header of the pages before it. */
const HEIGHTS = { bar: 'h-8', header: 'h-12' } as const;

/**
 * The logo of the site with the site name as its text alternative, or the
 * site name as text while the site has no logo. The logo keeps its aspect
 * ratio at most 240 pixels wide.
 */
export function SiteLogo({
    name,
    logoUrl,
    size,
}: {
    name: string;
    logoUrl: string | null;
    size: keyof typeof HEIGHTS;
}) {
    if (logoUrl === null) {
        return <>{name}</>;
    }
    return <img src={logoUrl} alt={name} className={`${HEIGHTS[size]} w-auto max-w-60 object-contain`} />;
}
