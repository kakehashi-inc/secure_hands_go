import { useId, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { PERMISSIONS, type SettingDefinition } from '../../../api/types';
import { Badge } from '../../../components/Badge';
import { Button } from '../../../components/Button';
import { EMAIL_INPUT, Checkbox } from '../../../components/Field';
import { LanguageOption } from '../../../components/LanguageOption';
import { CONTROL_HEIGHT, INPUT, INPUT_INLINE } from '../../../components/styles';
import { TimezoneSelect } from '../../../components/TimezonePicker';
import { formatBytes, formatNumber } from '../../../i18n/format';
import { LANGUAGES } from '../../../i18n/languages';
import { choiceLabel, settingHelp, settingLabel } from '../../../lib/settingLabels';
import { BYTE_UNITS, requirementOf, type ByteUnit, type InputValue, type Requirement } from '../../../lib/settingsForm';
import { FooterLinksField } from './FooterLinksField';
import { SettingCheckRow, SettingRow, describedBy, type SettingRowProps } from './SettingRow';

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

/** Returns how a setting is required, as text. */
function useRequirementText(requirement: Requirement): string {
    const { t } = useTranslation();
    switch (requirement.kind) {
        case 'required':
            return t('adminSettings.required');
        case 'optional':
            return t('common.optional');
        case 'when':
            return requirement.key === 'smtp.auth' && requirement.value === 'true'
                ? t('adminSettings.requiredWithAuth')
                : t('adminSettings.requiredWhen', {
                      setting: settingLabel(t, requirement.key),
                      value: requirement.value,
                  });
    }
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
 * The row of one setting of the definition, with the input of its kind: a
 * check box, a number, a size with its unit, a choice, a time zone, a text
 * or a list, the footer links, the permissions of new users, or a secret
 * that is never shown. The range and the default go beside a short input
 * and below a wide one, with the explanation, the note of a setting that
 * takes effect after a restart, and note.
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
    const range = useRangeText(def);
    const requirement = requirementOf(def);
    const requirementText = useRequirementText(requirement);
    // Short inputs leave room for the range at their right.
    const short =
        input.kind === 'bool' ||
        input.kind === 'bytes' ||
        (input.kind === 'text' && (def.type === 'int' || def.type === 'enum'));
    const texts = [
        settingHelp(t, def.key),
        short ? undefined : (range ?? undefined),
        def.restart_required ? t('adminSettings.restartRequired') : undefined,
        note,
    ].filter(v => v !== undefined);
    const row: SettingRowProps = {
        id,
        name: settingLabel(t, def.key),
        mark: showRequirement || requirement.kind === 'required' ? requirementText : undefined,
        aside: short ? range : null,
        help:
            texts.length > 0
                ? texts.map((text, i) => (
                      <span key={i}>
                          {i > 0 && ' '}
                          {text}
                      </span>
                  ))
                : undefined,
        error,
    };
    const control = {
        id,
        disabled,
        'aria-invalid': error ? true : undefined,
        'aria-describedby': describedBy(row),
    };

    switch (input.kind) {
        case 'bool':
            return (
                <SettingCheckRow
                    {...row}
                    checked={input.value}
                    disabled={disabled}
                    onChecked={value => onChange({ kind: 'bool', value })}
                />
            );
        case 'bytes':
            return (
                <SettingRow {...row}>
                    <div className='flex gap-2'>
                        <input
                            {...control}
                            aria-label={t('adminSettings.amount')}
                            className={`${INPUT_INLINE} w-28 text-right`}
                            inputMode='decimal'
                            autoComplete='off'
                            value={input.amount}
                            onChange={e => onChange({ ...input, amount: e.currentTarget.value })}
                        />
                        <select
                            aria-label={t('adminSettings.unit')}
                            disabled={disabled}
                            className={INPUT_INLINE}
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
                </SettingRow>
            );
        case 'links':
            return (
                <SettingRow {...row}>
                    <FooterLinksField links={input.value} onChange={value => onChange({ kind: 'links', value })} />
                </SettingRow>
            );
        case 'permissions':
            return (
                <SettingRow {...row}>
                    <div className='grid w-full gap-x-6 gap-y-2 pt-2 sm:grid-cols-2'>
                        {PERMISSIONS.map(p => (
                            <Checkbox
                                key={p}
                                label={t(`permissions.${p}`)}
                                disabled={disabled}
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
                </SettingRow>
            );
        case 'secret':
            return <SecretRow row={row} input={input} onChange={onChange} />;
        case 'list':
        case 'json':
            return (
                <SettingRow {...row} single>
                    <textarea
                        {...control}
                        className={`${INPUT} font-mono`}
                        rows={input.kind === 'list' ? 2 : 4}
                        spellCheck={false}
                        value={input.value}
                        onChange={e => onChange({ kind: input.kind, value: e.currentTarget.value })}
                    />
                </SettingRow>
            );
        case 'text':
            break;
    }
    const setText = (value: string) => onChange({ kind: 'text', value });
    if (def.type === 'enum') {
        const options = (def.enum ?? []).filter(v => choices === undefined || choices.includes(v));
        return (
            <SettingRow {...row} single>
                <select
                    {...control}
                    className={INPUT_INLINE}
                    value={input.value}
                    onChange={e => setText(e.currentTarget.value)}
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
                </select>
            </SettingRow>
        );
    }
    if (def.key === TIMEZONE_KEY) {
        return (
            <SettingRow {...row} single>
                <TimezoneSelect id={id} value={input.value} onChange={setText} disabled={disabled} />
            </SettingRow>
        );
    }
    if (MULTILINE_KEYS.has(def.key)) {
        return (
            <SettingRow {...row} single>
                <textarea
                    {...control}
                    className={INPUT}
                    rows={3}
                    maxLength={def.max_length}
                    value={input.value}
                    onChange={e => setText(e.currentTarget.value)}
                />
            </SettingRow>
        );
    }
    const kindProps =
        def.type === 'int'
            ? { inputMode: 'numeric' as const, className: `${INPUT_INLINE} w-28 text-right` }
            : def.type === 'email'
              ? { ...EMAIL_INPUT, className: INPUT }
              : def.type === 'url'
                ? { inputMode: 'url' as const, spellCheck: false, autoCapitalize: 'none', className: INPUT }
                : def.type === 'string'
                  ? { className: INPUT }
                  : { spellCheck: false, autoCapitalize: 'none', className: INPUT };
    return (
        <SettingRow {...row} single>
            <input
                {...control}
                {...kindProps}
                autoComplete='off'
                placeholder={placeholder}
                value={input.value}
                onChange={e => setText(e.currentTarget.value)}
            />
        </SettingRow>
    );
}

/**
 * The row of a secret setting, which is never shown: "Set" with "Change"
 * and "Remove" while a value is saved, and a password input for a new
 * value.
 */
function SecretRow({
    row,
    input,
    onChange,
}: {
    row: SettingRowProps;
    input: Extract<InputValue, { kind: 'secret' }>;
    onChange: (input: InputValue) => void;
}) {
    const { t } = useTranslation();
    if (input.set && input.action !== 'replace') {
        return (
            <SettingRow {...row}>
                <div className={`flex ${CONTROL_HEIGHT} flex-wrap items-center gap-2`}>
                    {input.action === 'clear' ? (
                        <>
                            <span className='text-danger'>{t('adminSettings.secretCleared')}</span>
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
            </SettingRow>
        );
    }
    return (
        <SettingRow {...row} single>
            <div className='flex w-full flex-wrap gap-2'>
                <div className='min-w-48 flex-1'>
                    <input
                        id={row.id}
                        type='password'
                        autoComplete='new-password'
                        className={INPUT}
                        aria-invalid={row.error ? true : undefined}
                        aria-describedby={describedBy(row)}
                        value={input.value}
                        onChange={e => {
                            const value = e.currentTarget.value;
                            onChange({ ...input, value, action: input.set || value !== '' ? 'replace' : 'keep' });
                        }}
                    />
                </div>
                {input.set && (
                    <Button size='sm' onClick={() => onChange({ ...input, action: 'keep', value: '' })}>
                        {t('adminSettings.secretKeep')}
                    </Button>
                )}
            </div>
        </SettingRow>
    );
}
