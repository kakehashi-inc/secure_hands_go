import { mkdirSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import type { Plugin } from 'vite';

/** A package whose modules are in the bundle. */
interface ReportPackage {
    /** The package directory, relative to the project root, with "/". */
    dir: string;
    /** The directories of the bundled modules, relative to dir ("" is dir itself). */
    moduleDirs: string[];
}

/** An emitted asset copied from a directory that the report tracks. */
interface ReportAsset {
    /** The output file, relative to the output directory. */
    file: string;
    /** The source file, relative to the project root. */
    source: string;
}

/** The content of the report file. */
interface Report {
    packages: ReportPackage[];
    assets: ReportAsset[];
}

/** Options of thirdPartyLicenses. */
interface Options {
    /** The report file, relative to the project root. */
    output: string;
    /** Source directories (relative to the project root) whose emitted assets are listed. */
    assetDirs: string[];
}

/** toPosix returns p with "/" as the separator. */
function toPosix(p: string): string {
    return p.split(path.sep).join('/');
}

/**
 * packageOf splits the module file id at its last node_modules directory and
 * returns the package directory and the module directory inside it, or null
 * for a file outside node_modules.
 */
function packageOf(id: string): { dir: string; moduleDir: string } | null {
    const parts = toPosix(id).split('/');
    const nm = parts.lastIndexOf('node_modules');
    if (nm < 0 || nm + 1 >= parts.length) {
        return null;
    }
    const nameLength = parts[nm + 1].startsWith('@') ? 2 : 1;
    const end = nm + 1 + nameLength;
    if (end >= parts.length) {
        return null;
    }
    return { dir: parts.slice(0, end).join('/'), moduleDir: parts.slice(end, -1).join('/') };
}

/**
 * thirdPartyLicenses writes, after a production build, the packages under
 * node_modules whose modules are part of the bundle and the emitted assets
 * that come from the given source directories. The license notice generator
 * reads the report.
 */
export default function thirdPartyLicenses(options: Options): Plugin {
    let root = process.cwd();
    return {
        name: 'third-party-licenses',
        apply: 'build',
        configResolved(config) {
            root = config.root;
        },
        generateBundle(_outputOptions, bundle) {
            const packages = new Map<string, Set<string>>();
            for (const rawId of this.getModuleIds()) {
                if (rawId.startsWith('\0')) {
                    continue;
                }
                const pkg = packageOf(rawId.replace(/[?#].*$/, ''));
                if (pkg === null) {
                    continue;
                }
                const dir = toPosix(path.relative(root, pkg.dir));
                const dirs = packages.get(dir) ?? new Set<string>();
                dirs.add(pkg.moduleDir);
                packages.set(dir, dirs);
            }

            const assetDirs = options.assetDirs.map(d => toPosix(d).replace(/\/*$/, '/'));
            const assets: ReportAsset[] = [];
            for (const item of Object.values(bundle)) {
                if (item.type !== 'asset') {
                    continue;
                }
                for (const original of item.originalFileNames) {
                    const source = toPosix(path.isAbsolute(original) ? path.relative(root, original) : original);
                    if (assetDirs.some(d => source.startsWith(d))) {
                        assets.push({ file: item.fileName, source });
                    }
                }
            }

            const report: Report = {
                packages: [...packages.entries()]
                    .map(([dir, dirs]) => ({ dir, moduleDirs: [...dirs].sort() }))
                    .sort((a, b) => (a.dir < b.dir ? -1 : a.dir > b.dir ? 1 : 0)),
                assets: assets.sort((a, b) => (a.file < b.file ? -1 : a.file > b.file ? 1 : 0)),
            };
            const file = path.resolve(root, options.output);
            mkdirSync(path.dirname(file), { recursive: true });
            writeFileSync(file, JSON.stringify(report, null, 2) + '\n');
        },
    };
}
