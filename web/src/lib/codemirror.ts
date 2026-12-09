// CodeMirror setup for CodeArea. Loaded on demand so pages without an editor stay light.
import { Compartment, EditorState, type Extension } from '@codemirror/state'
import { EditorView, crosshairCursor, drawSelection, dropCursor, highlightActiveLine, highlightActiveLineGutter, highlightSpecialChars, keymap, lineNumbers, rectangularSelection } from '@codemirror/view'
import { defaultKeymap, history, historyKeymap, indentWithTab } from '@codemirror/commands'
import { bracketMatching, foldGutter, foldKeymap, HighlightStyle, indentOnInput, indentUnit, StreamLanguage, syntaxHighlighting, type StreamParser } from '@codemirror/language'
import { highlightSelectionMatches, search, searchKeymap } from '@codemirror/search'
import { autocompletion, closeBrackets, closeBracketsKeymap, completionKeymap } from '@codemirror/autocomplete'
import { tags as t } from '@lezer/highlight'

const legacy = (p: Promise<StreamParser<unknown>>) => p.then((m) => StreamLanguage.define(m))

/** Language support by name or file extension; unknown names get plain text. */
const languages: Record<string, () => Promise<Extension>> = {
  html: () => import('@codemirror/lang-html').then((m) => m.html()),
  css: () => import('@codemirror/lang-css').then((m) => m.css()),
  js: () => import('@codemirror/lang-javascript').then((m) => m.javascript()),
  jsx: () => import('@codemirror/lang-javascript').then((m) => m.javascript({ jsx: true })),
  ts: () => import('@codemirror/lang-javascript').then((m) => m.javascript({ typescript: true })),
  tsx: () => import('@codemirror/lang-javascript').then((m) => m.javascript({ jsx: true, typescript: true })),
  php: () => import('@codemirror/lang-php').then((m) => m.php()),
  json: () => import('@codemirror/lang-json').then((m) => m.json()),
  py: () => import('@codemirror/lang-python').then((m) => m.python()),
  xml: () => import('@codemirror/lang-xml').then((m) => m.xml()),
  sql: () => import('@codemirror/lang-sql').then((m) => m.sql()),
  md: () => import('@codemirror/lang-markdown').then((m) => m.markdown()),
  yaml: () => import('@codemirror/lang-yaml').then((m) => m.yaml()),
  nginx: () => legacy(import('@codemirror/legacy-modes/mode/nginx').then((m) => m.nginx)),
  sh: () => legacy(import('@codemirror/legacy-modes/mode/shell').then((m) => m.shell)),
  ini: () => legacy(import('@codemirror/legacy-modes/mode/properties').then((m) => m.properties)),
  toml: () => legacy(import('@codemirror/legacy-modes/mode/toml').then((m) => m.toml)),
  go: () => legacy(import('@codemirror/legacy-modes/mode/go').then((m) => m.go)),
  dockerfile: () => legacy(import('@codemirror/legacy-modes/mode/dockerfile').then((m) => m.dockerFile)),
}
const aliases: Record<string, string> = {
  htm: 'html', blade: 'php', twig: 'html', vue: 'html', svelte: 'html', svg: 'xml', scss: 'css', less: 'css',
  mjs: 'js', cjs: 'js', json5: 'json', lock: 'json', markdown: 'md', yml: 'yaml', python: 'py', bash: 'sh', zsh: 'sh',
  env: 'ini', cnf: 'ini', properties: 'ini', service: 'ini', htaccess: 'nginx',
}

/** Picks a language from a name ("nginx") or a file name ("index.php", "Dockerfile", ".env"). */
export function languageFor(name = ''): (() => Promise<Extension>) | undefined {
  const full = name.toLowerCase()
  const n = full.split('/').pop() ?? ''
  if (n.endsWith('.conf')) return full.includes('nginx') ? languages.nginx : languages.ini
  if (n === 'dockerfile' || n.startsWith('dockerfile.')) return languages.dockerfile
  if (n.startsWith('.env')) return languages.ini
  const ext = n.includes('.') ? n.slice(n.lastIndexOf('.') + 1) : n
  if (n.endsWith('.blade.php')) return languages.php
  return languages[ext] ?? languages[aliases[ext] ?? '']
}

// Sublime Text's Monokai colours.
const monokai = HighlightStyle.define([
  { tag: [t.keyword, t.operatorKeyword, t.modifier, t.controlKeyword, t.definitionKeyword, t.moduleKeyword], color: '#f92672' },
  { tag: [t.operator, t.compareOperator, t.logicOperator, t.arithmeticOperator], color: '#f92672' },
  { tag: [t.string, t.special(t.string), t.regexp, t.attributeValue], color: '#e6db74' },
  { tag: [t.number, t.bool, t.null, t.atom, t.constant(t.name), t.standard(t.name)], color: '#ae81ff' },
  { tag: [t.comment, t.lineComment, t.blockComment, t.docComment, t.meta], color: '#88846f', fontStyle: 'italic' },
  { tag: [t.function(t.variableName), t.function(t.propertyName), t.className, t.definition(t.typeName)], color: '#a6e22e' },
  { tag: [t.typeName, t.namespace, t.self, t.special(t.variableName)], color: '#66d9ef', fontStyle: 'italic' },
  { tag: [t.tagName, t.heading], color: '#f92672' },
  { tag: [t.attributeName, t.propertyName, t.definition(t.propertyName)], color: '#a6e22e' },
  { tag: [t.variableName, t.labelName], color: '#f8f8f2' },
  { tag: [t.definition(t.variableName)], color: '#fd971f' },
  { tag: [t.punctuation, t.bracket, t.separator, t.angleBracket], color: '#f8f8f2' },
  { tag: t.link, color: '#66d9ef', textDecoration: 'underline' },
  { tag: t.emphasis, fontStyle: 'italic' },
  { tag: t.strong, fontWeight: 'bold' },
  { tag: t.invalid, color: '#f8f8f0', backgroundColor: '#f92672' },
])

const theme = EditorView.theme(
  {
    '&': { height: '100%', backgroundColor: '#272822', color: '#f8f8f2', fontSize: '12.5px' },
    '&.cm-focused': { outline: 'none' },
    '.cm-scroller': { fontFamily: 'ui-monospace, SFMono-Regular, Menlo, Consolas, monospace', lineHeight: '1.6' },
    '.cm-content': { caretColor: '#f8f8f0', padding: '8px 0' },
    '.cm-cursor, .cm-dropCursor': { borderLeftColor: '#f8f8f0', borderLeftWidth: '2px' },
    '&.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground, .cm-selectionBackground, .cm-content ::selection': { backgroundColor: '#49483e' },
    '.cm-activeLine': { backgroundColor: '#3e3d3240' },
    '.cm-gutters': { backgroundColor: '#272822', color: '#90908a', border: 'none', borderRight: '1px solid #3b3a32' },
    '.cm-activeLineGutter': { backgroundColor: '#3e3d32', color: '#f8f8f2' },
    '.cm-matchingBracket, &.cm-focused .cm-matchingBracket': { backgroundColor: 'transparent', outline: '1px solid #f8f8f2aa' },
    '.cm-selectionMatch': { backgroundColor: '#5a594a80' },
    '.cm-searchMatch': { backgroundColor: '#e6db7440', outline: '1px solid #e6db74' },
    '.cm-foldPlaceholder': { backgroundColor: '#3e3d32', border: 'none', color: '#f8f8f2' },
    '.cm-panels': { backgroundColor: '#1e1f1c', color: '#f8f8f2' },
    '.cm-panels input, .cm-panels button': { color: 'inherit' },
    '.cm-tooltip': { backgroundColor: '#1e1f1c', border: '1px solid #3b3a32', color: '#f8f8f2' },
    '.cm-tooltip-autocomplete > ul > li[aria-selected]': { backgroundColor: '#49483e', color: '#f8f8f2' },
  },
  { dark: true },
)

export interface EditorOptions {
  value: string
  language?: string
  readOnly?: boolean
  label?: string
  onChange?: (value: string) => void
  onSave?: () => void
}

export interface EditorHandle {
  setValue: (v: string) => void
  setReadOnly: (ro: boolean) => void
  focus: () => void
  destroy: () => void
}

/** Mounts an editor in parent. Callbacks are read through refs so they may change between renders. */
export function createEditor(parent: HTMLElement, opts: EditorOptions, cb: { current: Pick<EditorOptions, 'onChange' | 'onSave'> }): EditorHandle {
  const lang = new Compartment()
  const ro = new Compartment()
  let applying = false
  const view = new EditorView({
    parent,
    state: EditorState.create({
      doc: opts.value,
      extensions: [
        lineNumbers(),
        highlightActiveLineGutter(),
        highlightSpecialChars(),
        history(),
        foldGutter(),
        drawSelection(),
        dropCursor(),
        EditorState.allowMultipleSelections.of(true),
        indentOnInput(),
        indentUnit.of('    '),
        EditorState.tabSize.of(4),
        syntaxHighlighting(monokai),
        bracketMatching(),
        closeBrackets(),
        autocompletion({ activateOnTyping: false }),
        rectangularSelection(),
        crosshairCursor(),
        highlightActiveLine(),
        highlightSelectionMatches(),
        search({ top: true }),
        keymap.of([
          { key: 'Mod-s', preventDefault: true, run: () => (cb.current.onSave?.(), true) },
          ...closeBracketsKeymap,
          ...defaultKeymap,
          ...searchKeymap,
          ...historyKeymap,
          ...foldKeymap,
          ...completionKeymap,
          // Tab indents; Escape then Tab still leaves the editor for keyboard users.
          indentWithTab,
        ]),
        theme,
        lang.of([]),
        ro.of(EditorState.readOnly.of(!!opts.readOnly)),
        EditorView.contentAttributes.of(opts.label ? { 'aria-label': opts.label } : {}),
        EditorView.updateListener.of((u) => {
          if (u.docChanged && !applying) cb.current.onChange?.(u.state.doc.toString())
        }),
      ],
    }),
  })
  const load = languageFor(opts.language)
  load?.().then((ext) => view.dispatch({ effects: lang.reconfigure(ext) }), () => {})
  return {
    setValue: (v) => {
      if (v === view.state.doc.toString()) return
      applying = true
      view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: v } })
      applying = false
    },
    setReadOnly: (r) => view.dispatch({ effects: ro.reconfigure(EditorState.readOnly.of(r)) }),
    focus: () => view.focus(),
    destroy: () => view.destroy(),
  }
}
