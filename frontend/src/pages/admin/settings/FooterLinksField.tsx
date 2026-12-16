import { useId, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from '../../../components/Button';
import { Icon } from '../../../components/Icon';
import { FOCUS_RING, INPUT } from '../../../components/styles';
import { MAX_FOOTER_LINKS, type LinkInput } from '../../../lib/settingsForm';

/** How many characters a link label may have. */
const MAX_LABEL = 40;

const ICON_BUTTON = `rounded p-1 text-muted hover:bg-subtle hover:text-ink disabled:opacity-40 ${FOCUS_RING}`;

/**
 * The links of the footer of the public pages: up to five rows of a label
 * and an https URL in the order shown, each with buttons to move it up or
 * down and to remove it.
 */
export function FooterLinksField({
    legend,
    description,
    links,
    error,
    onChange,
}: {
    legend: ReactNode;
    description?: ReactNode;
    links: LinkInput[];
    error?: string | null;
    onChange: (links: LinkInput[]) => void;
}) {
    const { t } = useTranslation();
    const id = useId();
    const update = (i: number, patch: Partial<LinkInput>) =>
        onChange(links.map((l, j) => (j === i ? { ...l, ...patch } : l)));
    const move = (i: number, by: number) => {
        const next = [...links];
        const [row] = next.splice(i, 1);
        next.splice(i + by, 0, row);
        onChange(next);
    };
    return (
        <fieldset>
            <legend className='mb-1 text-sm font-medium text-ink'>{legend}</legend>
            {description !== undefined && <p className='mb-2 text-xs text-muted'>{description}</p>}
            {links.length === 0 && <p className='mb-2 text-sm text-muted'>{t('adminSettings.links.none')}</p>}
            <ol className='space-y-3'>
                {links.map((link, i) => (
                    <li key={i} className='flex flex-wrap items-end gap-2 rounded-md border border-line p-3'>
                        <div className='w-full sm:w-48'>
                            <label htmlFor={`${id}-label-${i}`} className='mb-1 block text-xs text-muted'>
                                {t('adminSettings.links.label', { n: i + 1 })}
                            </label>
                            <input
                                id={`${id}-label-${i}`}
                                className={INPUT}
                                dir='auto'
                                maxLength={MAX_LABEL}
                                value={link.label}
                                onChange={e => update(i, { label: e.currentTarget.value })}
                            />
                        </div>
                        <div className='min-w-0 flex-1 basis-56'>
                            <label htmlFor={`${id}-url-${i}`} className='mb-1 block text-xs text-muted'>
                                {t('adminSettings.links.url', { n: i + 1 })}
                            </label>
                            <input
                                id={`${id}-url-${i}`}
                                className={INPUT}
                                inputMode='url'
                                spellCheck={false}
                                autoCapitalize='none'
                                placeholder='https://'
                                value={link.url}
                                onChange={e => update(i, { url: e.currentTarget.value })}
                            />
                        </div>
                        <div className='flex gap-1 pb-1.5'>
                            <button
                                type='button'
                                className={ICON_BUTTON}
                                disabled={i === 0}
                                aria-label={t('adminSettings.links.up', { n: i + 1 })}
                                onClick={() => move(i, -1)}
                            >
                                <Icon name='arrow_upward' className='text-lg' />
                            </button>
                            <button
                                type='button'
                                className={ICON_BUTTON}
                                disabled={i === links.length - 1}
                                aria-label={t('adminSettings.links.down', { n: i + 1 })}
                                onClick={() => move(i, 1)}
                            >
                                <Icon name='arrow_downward' className='text-lg' />
                            </button>
                            <button
                                type='button'
                                className={ICON_BUTTON}
                                aria-label={t('adminSettings.links.remove', { n: i + 1 })}
                                onClick={() => onChange(links.filter((_, j) => j !== i))}
                            >
                                <Icon name='delete' className='text-lg' />
                            </button>
                        </div>
                    </li>
                ))}
            </ol>
            <Button
                size='sm'
                icon='add'
                className='mt-3'
                disabled={links.length >= MAX_FOOTER_LINKS}
                onClick={() => onChange([...links, { label: '', url: '' }])}
            >
                {t('adminSettings.links.add')}
            </Button>
            {error && <p className='mt-1 text-xs font-medium text-danger'>{error}</p>}
        </fieldset>
    );
}
