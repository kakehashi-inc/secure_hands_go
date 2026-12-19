import { useEffect, useId, useRef, useState, type ReactNode, type Ref } from 'react';
import { useTranslation } from 'react-i18next';
import { collectDropped } from '../uploads/drop';
import { Button } from './Button';

/** Reports whether a drag carries files. */
function hasFiles(e: DragEvent): boolean {
    return e.dataTransfer?.types.includes('Files') ?? false;
}

/** Reports whether a modal dialog that is not around el covers it. */
function covered(el: Element | null): boolean {
    return [...document.querySelectorAll('dialog[open]')].some(d => !d.contains(el));
}

/**
 * The area that takes files: a click anywhere on it opens the file
 * selection, as its button does, and it shows the target of a drop, which
 * may land anywhere on the page. onFiles gets the files (one unless
 * multiple) and how many folders a drop had, which are left out. While a
 * dialog covers it a drop does nothing.
 */
export function DropZone({
    onFiles,
    note,
    primary,
    multiple = true,
    testId = 'upload-input',
    ref,
}: {
    onFiles: (files: File[], folders: number) => void;
    /** The line under the button, such as the limits of the files. */
    note?: ReactNode;
    /** Draws the choice of files as the main operation of the page. */
    primary: boolean;
    /** Takes more than one file at once. */
    multiple?: boolean;
    /** The data-testid of the file input. */
    testId?: string;
    /** The button, to move the focus to it. */
    ref?: Ref<HTMLButtonElement>;
}) {
    const { t } = useTranslation();
    const id = useId();
    const input = useRef<HTMLInputElement>(null);
    const zone = useRef<HTMLDivElement>(null);
    const [dragging, setDragging] = useState(false);

    // The newest onFiles, for the listeners that are registered once.
    const take = (files: File[], folders: number) => onFiles(multiple ? files : files.slice(0, 1), folders);
    const filesRef = useRef(take);
    useEffect(() => {
        filesRef.current = take;
    });

    useEffect(() => {
        // A file that is dropped without preventDefault replaces the page.
        const onOver = (e: DragEvent) => {
            if (!hasFiles(e) || e.dataTransfer === null) {
                return;
            }
            e.preventDefault();
            const closed = covered(zone.current);
            e.dataTransfer.dropEffect = closed ? 'none' : 'copy';
            setDragging(!closed);
        };
        const onLeave = (e: DragEvent) => {
            if (e.relatedTarget === null) {
                setDragging(false);
            }
        };
        const onDrop = (e: DragEvent) => {
            if (!hasFiles(e) || e.dataTransfer === null) {
                return;
            }
            e.preventDefault();
            setDragging(false);
            if (covered(zone.current)) {
                return;
            }
            const items = e.dataTransfer.items;
            if (items.length > 0 && typeof items[0].webkitGetAsEntry === 'function') {
                const { files, folders } = collectDropped(items);
                filesRef.current(files, folders);
            } else {
                filesRef.current([...e.dataTransfer.files], 0);
            }
        };
        document.addEventListener('dragover', onOver);
        document.addEventListener('dragleave', onLeave);
        document.addEventListener('drop', onDrop);
        return () => {
            document.removeEventListener('dragover', onOver);
            document.removeEventListener('dragleave', onLeave);
            document.removeEventListener('drop', onDrop);
        };
    }, []);

    return (
        <>
            <div
                ref={zone}
                onClick={() => input.current?.click()}
                className={
                    'flex cursor-pointer flex-col items-center gap-2.5 rounded-lg border-2 border-dashed px-4 py-5 ' +
                    'text-center transition-colors ' +
                    (dragging ? 'border-accent bg-accent-soft' : 'border-line-strong hover:border-accent')
                }
            >
                <div className='flex flex-wrap items-center justify-center gap-x-4 gap-y-2'>
                    <span className='text-base text-balance break-keep wrap-anywhere sm:text-lg'>
                        {t('upload.dropHere')}
                    </span>
                    <Button
                        ref={ref}
                        variant={primary ? 'primary' : 'secondary'}
                        aria-describedby={note !== undefined ? `${id}-note` : undefined}
                    >
                        {t('upload.choose')}
                    </Button>
                </div>
                {note !== undefined && (
                    <p
                        id={`${id}-note`}
                        className='flex flex-wrap justify-center gap-x-4 text-sm break-keep wrap-anywhere text-muted'
                    >
                        {note}
                    </p>
                )}
            </div>
            <input
                ref={input}
                type='file'
                multiple={multiple}
                hidden
                data-testid={testId}
                onChange={e => {
                    const files = [...(e.currentTarget.files ?? [])];
                    e.currentTarget.value = '';
                    if (files.length > 0) {
                        take(files, 0);
                    }
                }}
            />
        </>
    );
}
