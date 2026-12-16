import { useId, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { PERMISSIONS, type SettingDefinition } from '../../../api/types';
import { Badge } from '../../../components/Badge';
import { Button } from '../../../components/Button';
import { Checkbox, EMAIL_INPUT, SelectField, TextAreaField, TextField } from '../../../components/Field';
import { LanguageOption } from '../../../components/LanguageOption';
import { INPUT } from '../../../components/styles';
import { TimezonePicker } from '../../../components/TimezonePicker';
import { formatBytes, formatNumber } from '../../../i18n/format';
import { LANGUAGES } from '../../../i18n/languages';
import { choiceLabel, settingHelp, settingLabel } from '../../../lib/settingLabels';
import { BYTE_UNITS, requirementOf, type ByteUnit, type InputValue, type Requirement } from '../../../lib/settingsForm';
import { FooterLinksField } from './FooterLinksField';

/** The setting whose choices are the languages of the site. */
const LANGUAGE_KEY = 'site.default_language';
/** The setting whose value is a time zone. */
const TIMEZONE_KEY = 'site.default_timezone';
/** The setting that holds several lines of text. */
const MULTILINE_KEYS = new Set(['site.login_notice']);

export interface SettingFieldProps {
    def: SettingDefinition;
    input: InputValue;
    onChange: (input: InputValue) => void;
    error?: string | null;
    /** Shows whether the setting is required, optional or required with another setting. */
    showRequirement?: boolean;
    /** More text under the input. */
    note?: ReactNode;
    /** The choices of an enum that may be chosen; every choice unless given. */
    choices?: readonly string[];
    placeholder?: string;
    disabled?: boolean;
}

/** The mark of how a setting is required. */
function RequirementBadge({ requirement }: { requirement: Requirement }) {
    const { t } = useTranslation();
    let text: string;
    switch (requirement.kind) {
        case 'required':
            text = t('adminSettings.required');
            break;
        case 'optional':
            text = t('adminSettings.optional');
            break;
        case 'when':
            text =
                requirement.key === 'smtp.auth' && requirement.value === 'true'
                    ? t('adminSettings.requiredWithAuth')
                    : t('adminSettings.requiredWhen', {
                          setting: settingLabel(t, requirement.key),
                          value: requirement.value,
                      });
    }
    return (
        <span className='ml-2 align-middle'>
            <Badge tone={requirement.kind === 'optional' ? 'neutral' : 'warning'}>{text}</Badge>
        </span>
    );
}

/** The range and the default of def as one line, or null when there is nothing to say. */
function useRangeText(def: SettingDefinition): string | null {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const parts: string[] = [];
    const amount = (n: number) => (def.type === 'bytes' ? formatBytes(n, lang) : formatNumber(n, lang));
    if ((def.type === 'int' || def.type === 'bytes') && def.minimum !== undefined && def.maximum !== undefined) {
        parts.push(t('adminSettings.range', { min: amount(def.minimum), max: amount(def.maximum) }));
    } else if (def.type === 'string' && def.max_length !== undefined) {
        parts.push(t('adminSettings.length', { min: def.min_length ?? 0, max: def.max_length }));
    }
    const d = def.default;
    if (def.type === 'int' || def.type === 'bytes') {
        if (typeof d === 'number') {
            parts.push(t('adminSettings.default', { value: amount(d) }));
        }
    } else if (def.type === 'bool') {
        parts.push(t('adminSettings.default', { value: d === true ? t('adminSettings.on') : t('adminSettings.off') }));
    } else if (def.type === 'enum' && typeof d === 'string' && d !== '') {
        const name = def.key === LANGUAGE_KEY ? LANGUAGES.find(l => l.code === d)?.name : undefined;
        parts.push(t('adminSettings.default', { value: name ?? choiceLabel(t, def.key, d) }));
    } else if (typeof d === 'string' && d !== '' && def.type !== 'secret') {
        parts.push(t('adminSettings.default', { value: d }));
    }
    return parts.length > 0 ? parts.join(' / ') : null;
}

/**
 * The input of one setting of the definition, chosen by its kind: a check
 * box, a number, a size with its unit, a choice, a time zone, a text or a
 * list, the footer links, the permissions of new users, or a secret that
 * is never shown. Its label is the name of the setting; under it go the
 * explanation, the range and the default, the note of a setting that takes
 * effect after a restart, and note.
 */
export function SettingField({
    def,
    input,
    onChange,
    error,
    showRequirement = false,
    note,
    choices,
    placeholder,
    disabled,
}: SettingFieldProps) {
    const { t } = useTranslation();
    const id = useId();
    const help = settingHelp(t, def.key);
    const range = useRangeText(def);
    const name = settingLabel(t, def.key);
    const requirement = requirementOf(def);
    const label = (
        <>
            {name}
            {(showRequirement || requirement.kind === 'required') && <RequirementBadge requirement={requirement} />}
        </>
    );
    const lines = [help, range, def.restart_required ? t('adminSettings.restartRequired') : undefined].filter(
        (s): s is string => s !== undefined && s !== null
    );
    const description =
        lines.length > 0 || note !== undefined ? (
            <>
                {lines.map(line => (
                    <span key={line} className='block'>
                        {line}
                    </span>
                ))}
                {note !== undefined && <span className='block'>{note}</span>}
            </>
        ) : undefined;

    switch (input.kind) {
        case 'bool':
            return (
                <div>
                    <Checkbox
                        label={label}
                        description={description}
                        checked={input.value}
                        disabled={disabled}
                        onChange={e => onChange({ kind: 'bool', value: e.currentTarget.checked })}
                    />
                    {error && <p className='mt-1 text-xs font-medium text-danger'>{error}</p>}
                </div>
            );
        case 'bytes':
            return (
                <fieldset disabled={disabled}>
                    <legend className='mb-1 text-sm font-medium text-ink'>{label}</legend>
                    <div className='flex max-w-xs gap-2'>
                        <label htmlFor={`${id}-amount`} className='sr-only'>
                            {t('adminSettings.amount')}
                        </label>
                        <input
                            id={`${id}-amount`}
                            className={INPUT}
                            inputMode='decimal'
                            autoComplete='off'
                            value={input.amount}
                            aria-invalid={error ? true : undefined}
                            aria-describedby={[description ? `${id}-desc` : '', error ? `${id}-err` : '']
                                .filter(Boolean)
                                .join(' ')}
                            onChange={e => onChange({ ...input, amount: e.currentTarget.value })}
                        />
                        <label htmlFor={`${id}-unit`} className='sr-only'>
                            {t('adminSettings.unit')}
                        </label>
                        <select
                            id={`${id}-unit`}
                            className={`${INPUT} w-24`}
                            value={input.unit}
                            onChange={e => onChange({ ...input, unit: e.currentTarget.value as ByteUnit })}
                        >
                            {(Object.keys(BYTE_UNITS) as ByteUnit[]).map(u => (
                                <option key={u} value={u}>
                                    {u === 'B' ? t('adminSettings.bytes') : u}
                                </option>
                            ))}
                        </select>
                    </div>
                    {description !== undefined && (
                        <p id={`${id}-desc`} className='mt-1 text-xs text-muted'>
                            {description}
                        </p>
                    )}
                    {error && (
                        <p id={`${id}-err`} className='mt-1 text-xs font-medium text-danger'>
                            {error}
                        </p>
                    )}
                </fieldset>
            );
        case 'links':
            return (
                <FooterLinksField
                    legend={label}
                    description={description}
                    links={input.value}
                    error={error}
                    onChange={value => onChange({ kind: 'links', value })}
                />
            );
        case 'permissions':
            return (
                <fieldset disabled={disabled}>
                    <legend className='mb-1 text-sm font-medium text-ink'>{label}</legend>
                    {description !== undefined && <p className='mb-2 text-xs text-muted'>{description}</p>}
                    <div className='grid gap-2 sm:grid-cols-2'>
                        {PERMISSIONS.map(p => (
                            <Checkbox
                                key={p}
                                label={t(`permissions.${p}`)}
                                checked={input.value.includes(p)}
                                onChange={e =>
                                    onChange({
                                        kind: 'permissions',
                                        value: e.currentTarget.checked
                                            ? [...input.value, p]
                                            : input.value.filter(v => v !== p),
                                    })
                                }
                            />
                        ))}
                    </div>
                    {error && <p className='mt-1 text-xs font-medium text-danger'>{error}</p>}
                </fieldset>
            );
        case 'secret':
            return (
                <SecretField label={label} description={description} input={input} onChange={onChange} error={error} />
            );
        case 'list':
        case 'json':
            return (
                <TextAreaField
                    label={label}
                    description={description}
                    error={error}
                    rows={input.kind === 'list' ? 3 : 4}
                    className='font-mono'
                    spellCheck={false}
                    disabled={disabled}
                    value={input.value}
                    onChange={e => onChange({ kind: input.kind, value: e.currentTarget.value })}
                />
            );
        case 'text':
            break;
    }
    if (def.type === 'enum') {
        const options = (def.enum ?? []).filter(v => choices === undefined || choices.includes(v));
        return (
            <SelectField
                label={label}
                description={description}
                error={error}
                disabled={disabled}
                value={input.value}
                onChange={e => onChange({ kind: 'text', value: e.currentTarget.value })}
                fieldClassName='max-w-md'
            >
                {options.map(v => {
                    const language = def.key === LANGUAGE_KEY ? LANGUAGES.find(l => l.code === v) : undefined;
                    return language !== undefined ? (
                        <LanguageOption key={v} language={language} />
                    ) : (
                        <option key={v} value={v}>
                            {choiceLabel(t, def.key, v)}
                        </option>
                    );
                })}
            </SelectField>
        );
    }
    if (def.key === TIMEZONE_KEY) {
        return (
            <div className='max-w-md'>
                <TimezonePicker
                    label={name}
                    value={input.value}
                    onChange={value => onChange({ kind: 'text', value })}
                />
                {description !== undefined && <p className='mt-1 text-xs text-muted'>{description}</p>}
                {error && <p className='mt-1 text-xs font-medium text-danger'>{error}</p>}
            </div>
        );
    }
    if (MULTILINE_KEYS.has(def.key)) {
        return (
            <TextAreaField
                label={label}
                description={description}
                error={error}
                rows={4}
                maxLength={def.max_length}
                disabled={disabled}
                value={input.value}
                onChange={e => onChange({ kind: 'text', value: e.currentTarget.value })}
            />
        );
    }
    const kindProps =
        def.type === 'int'
            ? { inputMode: 'numeric' as const, className: 'max-w-40' }
            : def.type === 'email'
              ? EMAIL_INPUT
              : def.type === 'url'
                ? { inputMode: 'url' as const, spellCheck: false, autoCapitalize: 'none' }
                : def.type === 'string'
                  ? {}
                  : { spellCheck: false, autoCapitalize: 'none' };
    return (
        <TextField
            label={label}
            description={description}
            error={error}
            disabled={disabled}
            autoComplete='off'
            placeholder={placeholder}
            fieldClassName='max-w-xl'
            value={input.value}
            onChange={e => onChange({ kind: 'text', value: e.currentTarget.value })}
            {...kindProps}
        />
    );
}

/**
 * The input of a secret setting, which is never shown: "Set" with
 * "Change" and "Remove" while a value is saved, and a password input for a
 * new value.
 */
function SecretField({
    label,
    description,
    input,
    onChange,
    error,
}: {
    label: ReactNode;
    description: ReactNode;
    input: Extract<InputValue, { kind: 'secret' }>;
    onChange: (input: InputValue) => void;
    error?: string | null;
}) {
    const { t } = useTranslation();
    const id = useId();
    if (input.set && input.action !== 'replace') {
        return (
            <div>
                <p id={id} className='mb-1 text-sm font-medium text-ink'>
                    {label}
                </p>
                <div className='flex flex-wrap items-center gap-2' role='group' aria-labelledby={id}>
                    {input.action === 'clear' ? (
                        <>
                            <span className='text-sm text-danger'>{t('adminSettings.secretCleared')}</span>
                            <Button size='sm' onClick={() => onChange({ ...input, action: 'keep' })}>
                                {t('common.cancel')}
                            </Button>
                        </>
                    ) : (
                        <>
                            <Badge tone='success'>{t('adminSettings.secretSet')}</Badge>
                            <Button size='sm' onClick={() => onChange({ ...input, action: 'replace', value: '' })}>
                                {t('adminSettings.secretChange')}
                            </Button>
                            <Button size='sm' variant='danger' onClick={() => onChange({ ...input, action: 'clear' })}>
                                {t('common.delete')}
                            </Button>
                        </>
                    )}
                </div>
                {description !== undefined && <p className='mt-1 text-xs text-muted'>{description}</p>}
                {error && <p className='mt-1 text-xs font-medium text-danger'>{error}</p>}
            </div>
        );
    }
    return (
        <div className='max-w-xl'>
            <TextField
                label={label}
                description={description}
                error={error}
                type='password'
                autoComplete='new-password'
                value={input.value}
                onChange={e => {
                    const value = e.currentTarget.value;
                    onChange({ ...input, value, action: input.set || value !== '' ? 'replace' : 'keep' });
                }}
            />
            {input.set && (
                <Button size='sm' className='mt-2' onClick={() => onChange({ ...input, action: 'keep', value: '' })}>
                    {t('adminSettings.secretKeep')}
                </Button>
            )}
        </div>
    );
}
