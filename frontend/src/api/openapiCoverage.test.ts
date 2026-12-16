// Checks that every request that the web interface sends to the API is an
// operation of Documents/openapi.json. The requests are the calls of api,
// apiFetch, apiURL and apiPath in the source files; their paths and methods
// are worked out from the code: literals, templates, conditional
// expressions, the constants in scope, the arguments of the calls of a
// function of the same file, the props of a component given in JSX, and
// the types made of string literals (from the TypeScript checker). Any
// other part of a path is a path parameter.
import ts from 'typescript';
import { describe, expect, it } from 'vitest';
import doc from '../../../Documents/openapi.json';

/** The functions of the API client whose first argument is an API path. */
const CALLEES = new Set(['api', 'apiFetch', 'apiURL', 'apiPath']);
/** The functions whose requests are always GET (links, downloads, event streams). */
const GET_ONLY = new Set(['apiURL', 'apiPath']);
/** The text of a part of a path that the code computes. */
const PARAM = '{}';
/** How deep the values are followed. */
const MAX_DEPTH = 10;

const configPath = ts.findConfigFile(ts.sys.getCurrentDirectory(), ts.sys.fileExists);
if (configPath === undefined) {
    throw new Error('tsconfig.json not found');
}
const config = ts.getParsedCommandLineOfConfigFile(
    configPath,
    {},
    {
        ...ts.sys,
        onUnRecoverableConfigFileDiagnostic: d => {
            throw new Error(ts.flattenDiagnosticMessageText(d.messageText, '\n'));
        },
    }
);
if (config === undefined) {
    throw new Error('tsconfig.json cannot be read');
}
const program = ts.createProgram(config.fileNames, config.options);
const checker = program.getTypeChecker();
/** The source files of the web interface, without the tests and the API client itself. */
const files = program
    .getSourceFiles()
    .filter(
        f =>
            !f.isDeclarationFile &&
            config.fileNames.includes(f.fileName) &&
            !f.fileName.endsWith('.test.ts') &&
            !f.fileName.endsWith('/src/api/client.ts')
    );

/** Visits every node of every file. */
function eachNode(visit: (node: ts.Node, file: ts.SourceFile) => void): void {
    for (const file of files) {
        const walk = (node: ts.Node): void => {
            visit(node, file);
            ts.forEachChild(node, walk);
        };
        walk(file);
    }
}

/** The JSX attributes of every element, by tag name. */
const jsxAttributes = new Map<string, ts.JsxAttribute[]>();
eachNode(node => {
    if (ts.isJsxAttribute(node)) {
        const tag = node.parent.parent.tagName.getText();
        jsxAttributes.set(tag, [...(jsxAttributes.get(tag) ?? []), node]);
    }
});

/** The arguments of the calls of a parameter's function, for one call. */
type Bindings = ReadonlyMap<ts.ParameterDeclaration, ts.Expression>;
const NONE: Bindings = new Map();

/** The name of a function: its declared name or that of the constant that holds it. */
function functionName(fn: ts.Node): string | undefined {
    if (ts.isFunctionDeclaration(fn) && fn.name !== undefined) {
        return fn.name.text;
    }
    if (
        (ts.isArrowFunction(fn) || ts.isFunctionExpression(fn)) &&
        ts.isVariableDeclaration(fn.parent) &&
        ts.isIdentifier(fn.parent.name)
    ) {
        return fn.parent.name.text;
    }
    return undefined;
}

/** Cartesian concatenation of two lists of texts. */
function concat(a: string[], b: string[]): string[] {
    return a.flatMap(x => b.map(y => x + y));
}

/** The possible texts of e. */
function resolve(e: ts.Expression, b: Bindings, depth: number): string[] {
    if (depth > MAX_DEPTH) {
        return [PARAM];
    }
    if (ts.isStringLiteral(e) || ts.isNoSubstitutionTemplateLiteral(e)) {
        return [e.text];
    }
    if (
        ts.isParenthesizedExpression(e) ||
        ts.isAsExpression(e) ||
        ts.isNonNullExpression(e) ||
        ts.isSatisfiesExpression(e)
    ) {
        return resolve(e.expression, b, depth + 1);
    }
    if (ts.isTemplateExpression(e)) {
        let out = [e.head.text];
        for (const span of e.templateSpans) {
            out = concat(concat(out, resolve(span.expression, b, depth + 1)), [span.literal.text]);
        }
        return out;
    }
    if (ts.isConditionalExpression(e)) {
        return [...resolve(e.whenTrue, b, depth + 1), ...resolve(e.whenFalse, b, depth + 1)];
    }
    if (ts.isBinaryExpression(e) && e.operatorToken.kind === ts.SyntaxKind.PlusToken) {
        return concat(resolve(e.left, b, depth + 1), resolve(e.right, b, depth + 1));
    }
    if (ts.isIdentifier(e)) {
        return resolveIdentifier(e, b, depth);
    }
    return literalsOf(e);
}

/** The string literals of the type of e, or a path parameter. */
function literalsOf(e: ts.Expression): string[] {
    const type = checker.getTypeAtLocation(e);
    const members = type.isUnion() ? type.types : [type];
    return members.every(m => m.isStringLiteral()) ? members.map(m => (m as ts.StringLiteralType).value) : [PARAM];
}

/**
 * The possible texts of the identifier id, from its declaration in scope: a
 * constant, a parameter (bound by b, or typed as literals), or a prop of a
 * component (its default and the values given in JSX).
 */
function resolveIdentifier(id: ts.Identifier, b: Bindings, depth: number): string[] {
    const name = id.text;
    for (let n: ts.Node | undefined = id.parent; n !== undefined; n = n.parent) {
        if (ts.isBlock(n) || ts.isSourceFile(n)) {
            let found: ts.VariableDeclaration | undefined;
            for (const st of n.statements) {
                if (ts.isVariableStatement(st) && st.pos < id.pos) {
                    for (const d of st.declarationList.declarations) {
                        if (ts.isIdentifier(d.name) && d.name.text === name && d.initializer !== undefined) {
                            found = d;
                        }
                    }
                }
            }
            if (found?.initializer !== undefined) {
                return resolve(found.initializer, b, depth + 1);
            }
        }
        if (ts.isFunctionLike(n)) {
            for (const p of n.parameters) {
                if (ts.isIdentifier(p.name) && p.name.text === name) {
                    const bound = b.get(p);
                    return bound !== undefined ? resolve(bound, NONE, depth + 1) : literalsOf(id);
                }
                if (ts.isObjectBindingPattern(p.name)) {
                    const el = p.name.elements.find(x => ts.isIdentifier(x.name) && x.name.text === name);
                    if (el !== undefined) {
                        return resolveProp(n, el, depth);
                    }
                }
            }
        }
    }
    return literalsOf(id);
}

/** The possible texts of the prop el of the component fn. */
function resolveProp(fn: ts.SignatureDeclaration, el: ts.BindingElement, depth: number): string[] {
    const out = el.initializer === undefined ? [] : resolve(el.initializer, NONE, depth + 1);
    const component = functionName(fn);
    const prop = (el.propertyName ?? el.name).getText();
    for (const attr of component === undefined ? [] : (jsxAttributes.get(component) ?? [])) {
        if (attr.name.getText() !== prop || attr.initializer === undefined) {
            continue;
        }
        if (ts.isStringLiteral(attr.initializer)) {
            out.push(attr.initializer.text);
        } else if (ts.isJsxExpression(attr.initializer) && attr.initializer.expression !== undefined) {
            out.push(...resolve(attr.initializer.expression, NONE, depth + 1));
        }
    }
    return out.length > 0 ? out : [PARAM];
}

/** The possible methods of a call of callee with the options opts. */
function methodsOf(callee: string, opts: ts.Expression | undefined, b: Bindings): string[] {
    if (GET_ONLY.has(callee) || opts === undefined) {
        return ['GET'];
    }
    if (!ts.isObjectLiteralExpression(opts)) {
        return [PARAM];
    }
    for (const p of opts.properties) {
        if (ts.isPropertyAssignment(p) && p.name.getText() === 'method') {
            return resolve(p.initializer, b, 0);
        }
        if (ts.isShorthandPropertyAssignment(p) && p.name.text === 'method') {
            return resolveIdentifier(p.name, b, 0);
        }
    }
    return ['GET'];
}

/**
 * The bindings of the calls of the nearest named function around node in
 * its file, one per call, or only NONE when nothing in the file calls it.
 */
function callContexts(node: ts.Node, file: ts.SourceFile): Bindings[] {
    let fn: ts.SignatureDeclaration | undefined;
    for (let n: ts.Node | undefined = node.parent; n !== undefined && fn === undefined; n = n.parent) {
        if (ts.isFunctionLike(n) && functionName(n) !== undefined) {
            fn = n;
        }
    }
    const name = fn === undefined ? undefined : functionName(fn);
    if (fn === undefined || name === undefined) {
        return [NONE];
    }
    const out: Bindings[] = [];
    const params = fn.parameters;
    const walk = (n: ts.Node): void => {
        if (ts.isCallExpression(n) && ts.isIdentifier(n.expression) && n.expression.text === name) {
            out.push(new Map(params.flatMap((p, i) => (i < n.arguments.length ? [[p, n.arguments[i]] as const] : []))));
        }
        ts.forEachChild(n, walk);
    };
    walk(file);
    return out.length > 0 ? out : [NONE];
}

/** A request of the web interface: its method, path and place. */
interface Request {
    method: string;
    path: string;
    where: string;
}

const requests: Request[] = [];
eachNode((node, file) => {
    if (!ts.isCallExpression(node) || !ts.isIdentifier(node.expression) || !CALLEES.has(node.expression.text)) {
        return;
    }
    const callee = node.expression.text;
    const [pathArg, opts] = node.arguments;
    if (
        pathArg === undefined ||
        (ts.isCallExpression(pathArg) && ts.isIdentifier(pathArg.expression) && pathArg.expression.text === 'apiPath')
    ) {
        return;
    }
    const line = file.getLineAndCharacterOfPosition(node.getStart()).line + 1;
    const where = `${file.fileName.slice(file.fileName.lastIndexOf('/src/') + 1)}:${line}`;
    for (const b of callContexts(node, file)) {
        for (const path of resolve(pathArg, b, 0)) {
            for (const method of methodsOf(callee, opts, b)) {
                requests.push({ method, path: path.split('?')[0], where });
            }
        }
    }
});

/** The operations of the API description as method and path segments. */
const operations = Object.entries((doc as unknown as { paths: Record<string, Record<string, unknown>> }).paths).flatMap(
    ([path, item]) =>
        Object.keys(item)
            .filter(m => ['get', 'post', 'put', 'patch', 'delete'].includes(m))
            .map(m => ({ method: m.toUpperCase(), segments: path.split('/') }))
);

/** Reports whether the API description has the operation of r. */
function described(r: Request): boolean {
    const segments = r.path.split('/');
    return operations.some(
        op =>
            op.method === r.method &&
            op.segments.length === segments.length &&
            op.segments.every((s, i) => (s.startsWith('{') ? segments[i] !== '' : s === segments[i]))
    );
}

describe('requests of the web interface', () => {
    it('finds the requests of the screens', () => {
        const distinct = new Set(requests.map(r => `${r.method} ${r.path}`));
        expect(distinct.size).toBeGreaterThan(100);
    });

    it('sends only operations of the API description', () => {
        const unknown = requests.filter(r => !described(r)).map(r => `${r.where}: ${r.method} ${r.path}`);
        expect(unknown).toEqual([]);
    });
});
