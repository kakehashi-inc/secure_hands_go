import { useTranslation } from 'react-i18next';
import { sitePath } from '../../basePath';
import { LoadError, Skeleton } from '../../components/Loading';
import { CARD, FOCUS_RING, TEXT_LINK } from '../../components/styles';
import { useDocumentTitle } from '../../hooks/useDocumentTitle';
import { useManualQuery } from '../../hooks/useManualQuery';
import { LEGAL_TEXT_PATHS, parseNoticeHeading, parseThirdPartyLicenses, readLegalText } from '../../lib/legal';

/** The license of this software, as the license text names it. */
const LICENSE_NAME = 'Apache License, Version 2.0';

/** The product name, for a NOTICE without a first paragraph. */
const PRODUCT_NAME = 'SecureHands';

const TEXT = 'whitespace-pre-wrap break-words font-mono text-xs leading-relaxed';

/** The links to the three license texts, each with what it holds. */
function LegalTextLinks() {
    const { t } = useTranslation();
    const links = [
        { path: LEGAL_TEXT_PATHS.license, description: t('legal.licenseFile') },
        { path: LEGAL_TEXT_PATHS.notice, description: t('legal.noticeFile') },
        { path: LEGAL_TEXT_PATHS.thirdParty, description: t('legal.thirdPartyFile') },
    ];
    return (
        <ul className='mt-4 space-y-2 text-sm'>
            {links.map(link => (
                <li key={link.path}>
                    <a href={sitePath(link.path)} className={`font-mono ${TEXT_LINK}`}>
                        {link.path.slice(link.path.lastIndexOf('/') + 1)}
                    </a>
                    <span className='ms-2 text-muted'>{link.description}</span>
                </li>
            ))}
        </ul>
    );
}

/**
 * /legal: the product name and the copyright holder from NOTICE, the license
 * of this software, the links to the license texts, the third-party software
 * of the release with their license texts, and the trademark notice of QR
 * Code. The license texts are shown as they are, in English.
 */
export function LegalPage() {
    const { t } = useTranslation();
    useDocumentTitle(t('page.legal'));
    const texts = useManualQuery('legal', signal =>
        Promise.all([
            readLegalText(LEGAL_TEXT_PATHS.notice, signal),
            readLegalText(LEGAL_TEXT_PATHS.thirdParty, signal),
        ])
    );
    const notice = texts.data === undefined ? null : parseNoticeHeading(texts.data[0]);
    const product = notice?.product ?? PRODUCT_NAME;
    const components = texts.data === undefined ? null : parseThirdPartyLicenses(texts.data[1]);

    return (
        <>
            <h1 className='text-2xl font-semibold tracking-tight'>{t('page.legal')}</h1>
            {texts.data === undefined && (
                <div className='mt-6'>
                    {texts.error !== undefined ? <LoadError error={texts.error} retry={texts.reload} /> : <Skeleton />}
                </div>
            )}
            {texts.data !== undefined && (
                <>
                    <section aria-labelledby='legal-product' className={`mt-6 p-6 ${CARD}`}>
                        <h2 id='legal-product' className='text-lg font-semibold'>
                            {product}
                        </h2>
                        {notice?.copyright.map(line => (
                            <p key={line} className='mt-1 text-sm'>
                                {line}
                            </p>
                        ))}
                        <p className='mt-4 text-sm leading-relaxed'>
                            {t('legal.license', { product, license: LICENSE_NAME })}
                        </p>
                        <LegalTextLinks />
                    </section>
                    <section aria-labelledby='legal-third-party' className='mt-8'>
                        <h2 id='legal-third-party' className='text-lg font-semibold'>
                            {t('legal.thirdParty')}
                        </h2>
                        <p className='mt-2 text-sm leading-relaxed text-muted'>
                            {t('legal.thirdPartyDescription', { product })}
                        </p>
                        {components === null ? (
                            <pre className={`mt-4 p-4 ${CARD} ${TEXT}`}>{texts.data[1]}</pre>
                        ) : (
                            <ul className={`mt-4 divide-y divide-line ${CARD}`}>
                                {components.map(c => (
                                    <li key={c.name}>
                                        <details>
                                            <summary
                                                className={`flex cursor-pointer flex-wrap items-baseline gap-x-3 gap-y-1 rounded-lg px-4 py-3 text-sm hover:bg-subtle ${FOCUS_RING}`}
                                            >
                                                <span className='font-medium break-all'>{c.name}</span>
                                                <span className='text-xs text-muted'>
                                                    {t('legal.licenseOf', { license: c.license })}
                                                </span>
                                            </summary>
                                            <pre className={`border-t border-line px-4 py-3 ${TEXT}`}>{c.text}</pre>
                                        </details>
                                    </li>
                                ))}
                            </ul>
                        )}
                    </section>
                </>
            )}
            <p className='mt-8 text-xs text-muted'>{t('legal.qrTrademark')}</p>
        </>
    );
}
