import { useTranslation } from 'react-i18next';
import { sitePath } from '../basePath';
import { PAGE_BRANDING } from '../site';
import { MachineTranslationNotice } from './MachineTranslationNotice';
import { FOCUS_RING } from './styles';

const LINK = `rounded text-muted underline-offset-2 hover:text-ink hover:underline ${FOCUS_RING}`;

/** The path of the list of the third-party licenses. */
export const LICENSES_PATH = '/legal/THIRD_PARTY_LICENSES.txt';

/**
 * The bottom of the pages before login: the links that the site set, the
 * privacy policy, the third-party licenses and the machine translation note.
 */
export function PublicFooter() {
    const { t } = useTranslation();
    const { footerLinks, privacyPolicyUrl } = PAGE_BRANDING;
    return (
        <footer className='border-t border-line'>
            <nav aria-label={t('footer.label')} className='mx-auto max-w-5xl px-4 pt-4'>
                <ul className='flex flex-wrap justify-center gap-x-5 gap-y-2 text-xs'>
                    {footerLinks.map(link => (
                        <li key={`${link.label} ${link.url}`}>
                            <a href={link.url} className={LINK}>
                                {link.label}
                            </a>
                        </li>
                    ))}
                    {privacyPolicyUrl !== null && (
                        <li>
                            <a href={privacyPolicyUrl} className={LINK}>
                                {t('footer.privacyPolicy')}
                            </a>
                        </li>
                    )}
                    <li>
                        <a href={sitePath(LICENSES_PATH)} className={LINK}>
                            {t('footer.licenses')}
                        </a>
                    </li>
                </ul>
            </nav>
            <MachineTranslationNotice />
        </footer>
    );
}
