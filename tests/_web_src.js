'use strict';
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { stripTypeScriptTypes } = require('node:module');

const ROOT = path.resolve(__dirname, '..');
const SRC = path.join(ROOT, 'web', 'src');

function loadExport(filePath, exportName) {
  const raw = fs.readFileSync(filePath, 'utf8');
  const stripped = stripTypeScriptTypes(raw, { mode: 'strip' });
  const rewritten = stripped.replace(
    new RegExp(`^\\s*export\\s+const\\s+${exportName}\\b`),
    'globalThis.__ownlineOut',
  );
  const ctx = vm.createContext({ __ownlineOut: undefined });
  vm.runInContext(rewritten, ctx, { filename: filePath });
  return String(ctx.__ownlineOut || '');
}

function normalizeName(name, ext) {
  return name.replace(/\.(html|css|js|ts)$/, '') + ext;
}

function readView(name) {
  return loadExport(path.join(SRC, 'views', normalizeName(name, '.ts')), 'html');
}

function readStyle(name) {
  return loadExport(path.join(SRC, 'styles', normalizeName(name, '.ts')), 'css');
}

function readTsRaw(name) {
  return fs.readFileSync(path.join(SRC, 'ts', normalizeName(name, '.ts')), 'utf8');
}

function readTsJs(name) {
  return stripTypeScriptTypes(readTsRaw(name), { mode: 'strip' });
}

function listViews() {
  return fs.readdirSync(path.join(SRC, 'views')).filter((f) => f.endsWith('.ts')).sort();
}

function listStyles() {
  return fs.readdirSync(path.join(SRC, 'styles')).filter((f) => f.endsWith('.ts')).sort();
}

function listTs() {
  return fs.readdirSync(path.join(SRC, 'ts')).filter((f) => f.endsWith('.ts') && !f.endsWith('.d.ts')).sort();
}

module.exports = { ROOT, SRC, readView, readStyle, readTsRaw, readTsJs, listViews, listStyles, listTs };
