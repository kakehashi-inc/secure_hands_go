import { useId } from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from '../../../components/Button';
import { Icon } from '../../../components/Icon';
import { ICON_BUTTON, INPUT } from '../../../components/styles';
import { MAX_FOOTER_LINKS, type LinkInput } from '../../../lib/settingsForm';

/** How many characters a link label may have. */
const MAX_LABEL = 40;

/**
 * The links of the footer of the public pages: up to five rows of a label
 * and an https URL in the order shown, each with buttons to move it up or
 * down and to remove it.
 */
export function FooterLinksField({ links, onChange }: { links: LinkInput[]; onChange: (links: LinkInput[]) => void }) {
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
        <div className='w-full'>
            <ol className='divide-y divide-line'>
                {links.map((link, i) => (
                    <li key={i} className='flex flex-wrap items-end gap-2 py-3 first:pt-0'>
                        <div className='min-w-40 flex-1'>
                            <label htmlFor={`${id}-label-${i}`} className='mb-1 block text-sm text-muted'>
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
                        <div className='min-w-0 flex-2 basis-56'>
                            <label htmlFor={`${id}-url-${i}`} className='mb-1 block text-sm text-muted'>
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
                        <div className='flex'>
                            <button
                                type='button'
                                className={ICON_BUTTON}
                                disabled={i === 0}
                                aria-label={t('adminSettings.links.up', { n: i + 1 })}
                                onClick={() => move(i, -1)}
                            >
                                <Icon name='arrow_upward' className='text-xl' />
                            </button>
                            <button
                                type='button'
                                className={ICON_BUTTON}
                                disabled={i === links.length - 1}
                                aria-label={t('adminSettings.links.down', { n: i + 1 })}
                                onClick={() => move(i, 1)}
                            >
                                <Icon name='arrow_downward' className='text-xl' />
                            </button>
                            <button
                                type='button'
                                className={ICON_BUTTON}
                                aria-label={t('adminSettings.links.remove', { n: i + 1 })}
                                onClick={() => onChange(links.filter((_, j) => j !== i))}
                            >
                                <Icon name='delete' className='text-xl' />
                            </button>
                        </div>
                    </li>
                ))}
            </ol>
            <Button
                size='sm'
                icon='add'
                disabled={links.length >= MAX_FOOTER_LINKS}
                onClick={() => onChange([...links, { label: '', url: '' }])}
            >
                {t('adminSettings.links.add')}
            </Button>
        </div>
    );
}
