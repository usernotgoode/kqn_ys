import fs from 'node:fs';
import path from 'node:path';
import { createRequire } from 'node:module';

// 检查正式入口的源码依赖，避免注释和测试夹具误报；动态业务数据仍需页面验收。
const FORBIDDEN = /模拟|测试|开发预览|预览|待确认|待适配|待接入|预留|随\s*485|不影响清单显示|未接入也保留|每行对应一条上传数据/;

function collectBackendFiles(basePath) {
  if (!fs.existsSync(basePath)) return [];
  const st = fs.statSync(basePath);
  if (st.isFile()) return [basePath];
  const out = [];
  for (const entry of fs.readdirSync(basePath, { withFileTypes: true })) {
    const full = path.join(basePath, entry.name);
    if (entry.isDirectory()) {
      out.push(...collectBackendFiles(full));
    } else if (
      (entry.name.endsWith('.go') && !entry.name.endsWith('_test.go')) ||
      entry.name.endsWith('.json')
    ) {
      out.push(full);
    }
  }
  return out;
}

export function runUiCopyCheck(webRoot, backendPaths = []) {
  const resolvePackage = createRequire(path.join(webRoot, 'package.json'));
  const ts = resolvePackage('typescript');
  const { parse } = resolvePackage('@vue/compiler-sfc');
  const visited = new Set(), failures = [];

  function check(text, file, line) {
    if (FORBIDDEN.test(text)) failures.push(`${path.relative(webRoot, file)}:${line} ${text.trim().slice(0, 100)}`);
  }
  function script(source, file) {
    const ast = ts.createSourceFile(file, source, ts.ScriptTarget.Latest, true);
    function walk(node) {
      if (ts.isStringLiteralLike(node) || ts.isTemplateHead(node) || ts.isTemplateMiddle(node) || ts.isTemplateTail(node)) {
        check(node.text, file, ast.getLineAndCharacterOfPosition(node.getStart()).line + 1);
      }
      if ((ts.isImportDeclaration(node) || ts.isExportDeclaration(node)) && node.moduleSpecifier) follow(node.moduleSpecifier.text, file);
      if (ts.isCallExpression(node) && node.expression.kind === ts.SyntaxKind.ImportKeyword && node.arguments[0] && ts.isStringLiteral(node.arguments[0])) follow(node.arguments[0].text, file);
      ts.forEachChild(node, walk);
    }
    walk(ast);
  }
  function follow(name, from) {
    if (name?.startsWith('@ihmeng/touch-ui/')) {
      const resolved = resolvePackage.resolve(name);
      if (/\.(vue|ts|js|mjs)$/.test(resolved)) visit(resolved);
      return;
    }
    if (!name?.startsWith('.')) return;
    const base = path.resolve(path.dirname(from), name);
    const file = [base, `${base}.ts`, `${base}.js`, `${base}/index.ts`].find(p => fs.existsSync(p) && fs.statSync(p).isFile());
    if (file && /\.(vue|ts|js|mjs)$/.test(file)) visit(file);
  }
  function visit(file) {
    if (visited.has(file)) return;
    visited.add(file);
    const source = fs.readFileSync(file, 'utf8');
    if (!file.endsWith('.vue')) return script(source, file);
    const { descriptor } = parse(source, { filename: file });
    const template = descriptor.template?.content.replace(/<!--[\s\S]*?-->/g, '') || '';
    template.split('\n').forEach((line, i) => check(line, file, i + 1));
    for (const block of [descriptor.script, descriptor.scriptSetup]) if (block) script(block.content, file);
  }

  visit(path.join(webRoot, 'src/main.ts'));
  if (process.env.UI_COPY_WEB_ONLY !== '1') {
    for (const rel of backendPaths) {
      const target = path.resolve(webRoot, rel);
      for (const file of collectBackendFiles(target)) {
        fs.readFileSync(file, 'utf8').split('\n').forEach((line, i) => {
          const trimmed = line.trim();
          if (!trimmed.startsWith('//') && !trimmed.startsWith('/*') && !trimmed.startsWith('*')) {
            check(line.split('//')[0], file, i + 1);
          }
        });
      }
    }
  }
  if (failures.length) {
    console.error('正式界面文案检查失败：\n' + failures.join('\n'));
    process.exitCode = 1;
  } else {
    console.log(`正式界面文案检查通过（${visited.size}个前端入口依赖文件及后端接口文案）。`);
  }
}
