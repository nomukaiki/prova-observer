import { Fragment, type ReactNode } from "react";

/**
 * A small Markdown renderer for text agents write: proof summaries and note evidence.
 *
 * It builds React elements directly and never uses innerHTML, so raw HTML in the
 * source is shown as text. Links keep only http(s) and mailto URLs and open in a
 * new tab. Supported: paragraphs (single newlines are line breaks, as in GitHub
 * comments), headings, bullet and numbered lists (nested by indentation, task
 * boxes), block quotes, fenced code, rules, GitHub tables, and inline bold,
 * italic, strikethrough, code, links and bare URLs.
 */
export function Markdown({ text, className }: { text: string; className?: string }) {
  return <div className={className ? `md ${className}` : "md"}>{renderBlocks(text.replace(/\r\n?/g, "\n").split("\n"), "b")}</div>;
}

/** Plain text of a Markdown string, for one-line previews such as list rows. */
export function markdownToText(text: string): string {
  return text
    .replace(/\r\n?/g, "\n")
    .replace(/^```.*$/gm, "")
    .replace(/^\s{0,3}(#{1,6}\s+|>\s?|[-*+]\s+(\[[ xX]\]\s+)?|\d+[.)]\s+)/gm, "")
    .replace(/^\s*\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?\s*$/gm, "")
    .replace(/^\s*([-*_])(\s*\1){2,}\s*$/gm, "")
    .replace(/\[([^\]]+)\]\((?:[^()\s]|\([^()\s]*\))+\)/g, "$1")
    .replace(/(\*\*|__|~~)(.+?)\1/g, "$2")
    .replace(/(^|[^\w*])[*_]([^*_\s][^*_]*?)[*_](?=[^\w*]|$)/g, "$1$2")
    .replace(/`([^`]+)`/g, "$1")
    .replace(/\\([\\`*_{}[\]()#+\-.!~|>])/g, "$1")
    .replace(/\|/g, " ")
    .replace(/[ \t]+/g, " ")
    .replace(/\s*\n\s*/g, " ")
    .trim();
}

const FENCE = /^\s{0,3}(`{3,}|~{3,})\s*([\w+-]*)/;
const HEADING = /^\s{0,3}(#{1,6})\s+(.*?)\s*#*\s*$/;
const RULE = /^\s{0,3}([-*_])(\s*\1){2,}\s*$/;
const QUOTE = /^\s{0,3}>\s?(.*)$/;
const ITEM = /^(\s*)([-*+]|\d{1,9}[.)])\s+(.*)$/;
const TABLE_SEP = /^\s*\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?\s*$/;

const blank = (l: string) => l.trim() === "";
const indentOf = (l: string) => (l.match(/^\s*/)?.[0] ?? "").replace(/\t/g, "    ").length;

function startsBlock(line: string, next?: string): boolean {
  return (
    FENCE.test(line) ||
    HEADING.test(line) ||
    RULE.test(line) ||
    QUOTE.test(line) ||
    ITEM.test(line) ||
    (line.includes("|") && next !== undefined && TABLE_SEP.test(next) && next.includes("-"))
  );
}

function renderBlocks(lines: string[], keyPrefix: string): ReactNode[] {
  const out: ReactNode[] = [];
  let i = 0;
  const key = () => `${keyPrefix}${out.length}`;
  while (i < lines.length) {
    const line = lines[i];
    if (blank(line)) {
      i++;
      continue;
    }

    const fence = line.match(FENCE);
    if (fence) {
      const close = new RegExp(`^\\s{0,3}${fence[1][0]}{${fence[1].length},}\\s*$`);
      const body: string[] = [];
      i++;
      while (i < lines.length && !close.test(lines[i])) body.push(lines[i++]);
      i++; // closing fence (or end of text)
      out.push(
        <pre key={key()}>
          <code>{body.join("\n")}</code>
        </pre>,
      );
      continue;
    }

    const heading = line.match(HEADING);
    if (heading) {
      // Headings sit inside a page that already has a title: h3 at most.
      const level = Math.min(6, heading[1].length + 2);
      const Tag = `h${level}` as "h3";
      out.push(<Tag key={key()}>{renderInline(heading[2], key())}</Tag>);
      i++;
      continue;
    }

    if (RULE.test(line)) {
      out.push(<hr key={key()} />);
      i++;
      continue;
    }

    if (QUOTE.test(line)) {
      const body: string[] = [];
      while (i < lines.length && !blank(lines[i]) && (QUOTE.test(lines[i]) || body.length > 0)) {
        const q = lines[i].match(QUOTE);
        if (!q && startsBlock(lines[i])) break;
        body.push(q ? q[1] : lines[i]);
        i++;
      }
      const k = key();
      out.push(<blockquote key={k}>{renderBlocks(body, `${k}.`)}</blockquote>);
      continue;
    }

    if (ITEM.test(line)) {
      const [node, next] = renderList(lines, i, key());
      out.push(node);
      i = next;
      continue;
    }

    if (line.includes("|") && i + 1 < lines.length && TABLE_SEP.test(lines[i + 1]) && lines[i + 1].includes("-")) {
      const [node, next] = renderTable(lines, i, key());
      out.push(node);
      i = next;
      continue;
    }

    const para: string[] = [];
    while (i < lines.length && !blank(lines[i]) && (para.length === 0 || !startsBlock(lines[i], lines[i + 1]))) {
      para.push(lines[i].trim());
      i++;
    }
    const k = key();
    out.push(<p key={k}>{withBreaks(para, k)}</p>);
  }
  return out;
}

function withBreaks(lines: string[], k: string): ReactNode[] {
  return lines.map((l, n) => (
    <Fragment key={n}>
      {n > 0 && <br />}
      {renderInline(l, `${k}.${n}`)}
    </Fragment>
  ));
}

/** Renders the list starting at lines[start]; returns it and the index after it. */
function renderList(lines: string[], start: number, k: string): [ReactNode, number] {
  const first = lines[start].match(ITEM)!;
  const baseIndent = indentOf(first[1]);
  const ordered = /\d/.test(first[2]);
  const items: { lines: string[] }[] = [];
  let i = start;
  let sawBlank = false;
  while (i < lines.length) {
    const line = lines[i];
    if (blank(line)) {
      sawBlank = true;
      i++;
      continue;
    }
    const m = line.match(ITEM);
    const ind = indentOf(line);
    if (m && ind <= baseIndent + 1 && /\d/.test(m[2]) === ordered && ind >= baseIndent - 1) {
      items.push({ lines: [m[3]] });
      sawBlank = false;
      i++;
      continue;
    }
    if (ind > baseIndent && items.length > 0) {
      // Nested list or continuation of the current item.
      const cur = items[items.length - 1];
      if (sawBlank) cur.lines.push("");
      cur.lines.push(line.slice(Math.min(ind, baseIndent + 2)));
      sawBlank = false;
      i++;
      continue;
    }
    if (!sawBlank && !startsBlock(line) && items.length > 0) {
      // Lazy continuation line.
      items[items.length - 1].lines.push(line.trim());
      i++;
      continue;
    }
    break;
  }
  const Tag = ordered ? "ol" : "ul";
  const startNum = ordered ? parseInt(first[2], 10) : undefined;
  const node = (
    <Tag key={k} start={startNum !== undefined && startNum !== 1 ? startNum : undefined}>
      {items.map((it, n) => {
        const ik = `${k}.${n}`;
        const task = it.lines[0].match(/^\[([ xX])\]\s+(.*)$/);
        const head = task ? task[2] : it.lines[0];
        const rest = it.lines.slice(1);
        // The first lines up to a nested block stay inline, like a tight list.
        let split = 0;
        while (split < rest.length && !blank(rest[split]) && !startsBlock(rest[split].trimStart())) split++;
        const inline = [head, ...rest.slice(0, split).map((l) => l.trim())];
        const nested = rest.slice(split);
        return (
          <li key={ik} className={task ? "task" : undefined}>
            {task && <input type="checkbox" checked={task[1] !== " "} disabled readOnly aria-label={task[1] !== " " ? "Done" : "Not done"} />}
            {withBreaks(inline, ik)}
            {nested.length > 0 && renderBlocks(nested.map((l) => l.replace(/^\s{0,4}/, "")), `${ik}.`)}
          </li>
        );
      })}
    </Tag>
  );
  return [node, i];
}

function splitRow(line: string): string[] {
  let s = line.trim();
  if (s.startsWith("|")) s = s.slice(1);
  if (s.endsWith("|") && !s.endsWith("\\|")) s = s.slice(0, -1);
  return s.split(/(?<!\\)\|/).map((c) => c.trim().replace(/\\\|/g, "|"));
}

function renderTable(lines: string[], start: number, k: string): [ReactNode, number] {
  const head = splitRow(lines[start]);
  const align = splitRow(lines[start + 1]).map((c) =>
    c.startsWith(":") && c.endsWith(":") ? "center" : c.endsWith(":") ? "right" : undefined,
  );
  let i = start + 2;
  const rows: string[][] = [];
  while (i < lines.length && !blank(lines[i]) && lines[i].includes("|")) rows.push(splitRow(lines[i++]));
  const node = (
    <div className="md-table" key={k}>
      <table>
        <thead>
          <tr>
            {head.map((c, n) => (
              <th key={n} style={align[n] ? { textAlign: align[n] } : undefined}>
                {renderInline(c, `${k}.h${n}`)}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.map((r, rn) => (
            <tr key={rn}>
              {head.map((_, n) => (
                <td key={n} style={align[n] ? { textAlign: align[n] } : undefined}>
                  {renderInline(r[n] ?? "", `${k}.${rn}.${n}`)}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
  return [node, i];
}

const INLINE = new RegExp(
  [
    String.raw`\\(?<esc>[\\\x60*_{}\[\]()#+\-.!~|>])`,
    String.raw`(?<tick>\x60+)(?<code>[\s\S]+?)\k<tick>`,
    String.raw`\[(?<label>[^\]]+)\]\((?<href>(?:[^()\s]|\([^()\s]*\))+)(?:\s+"[^"]*")?\)`,
    String.raw`\*\*(?<b1>\S(?:[\s\S]*?\S)?)\*\*`,
    String.raw`(?<![\w])__(?<b2>\S(?:[\s\S]*?\S)?)__(?![\w])`,
    String.raw`~~(?<del>\S(?:[\s\S]*?\S)?)~~`,
    String.raw`\*(?<i1>[^*\s](?:[^*]*?[^*\s])?)\*`,
    String.raw`(?<![\w])_(?<i2>[^_\s](?:[^_]*?[^_\s])?)_(?![\w])`,
    String.raw`(?<url>https?:\/\/[^\s<>]*[^\s<>.,;:!?'")\]*_])`,
  ].join("|"),
  "g",
);

/** Only these URL schemes become links; anything else stays plain text. */
export function safeHref(href: string): string | undefined {
  const h = href.trim();
  if (/^(https?:|mailto:)/i.test(h)) return h;
  if (/^(#|\/(?!\/))/.test(h)) return h; // in-page and same-site links
  return undefined;
}

function link(href: string, children: ReactNode, k: string): ReactNode {
  const safe = safeHref(href);
  if (!safe) return <Fragment key={k}>{children}</Fragment>;
  const external = /^(https?:|mailto:)/i.test(safe);
  return (
    <a key={k} href={safe} {...(external ? { target: "_blank", rel: "noreferrer noopener" } : {})}>
      {children}
    </a>
  );
}

function renderInline(text: string, k: string): ReactNode[] {
  const out: ReactNode[] = [];
  let last = 0;
  const re = new RegExp(INLINE.source, "g");
  let m: RegExpExecArray | null;
  while ((m = re.exec(text))) {
    if (m.index > last) out.push(text.slice(last, m.index));
    const g = m.groups!;
    const ik = `${k}.${out.length}`;
    if (g.esc !== undefined) out.push(g.esc);
    else if (g.code !== undefined) out.push(<code key={ik}>{g.code.replace(/^ (.+) $/, "$1")}</code>);
    else if (g.label !== undefined) out.push(link(g.href, renderInline(g.label, ik), ik));
    else if (g.b1 !== undefined || g.b2 !== undefined) out.push(<strong key={ik}>{renderInline(g.b1 ?? g.b2, ik)}</strong>);
    else if (g.del !== undefined) out.push(<del key={ik}>{renderInline(g.del, ik)}</del>);
    else if (g.i1 !== undefined || g.i2 !== undefined) out.push(<em key={ik}>{renderInline(g.i1 ?? g.i2, ik)}</em>);
    else if (g.url !== undefined) out.push(link(g.url, g.url, ik));
    last = re.lastIndex;
  }
  if (last < text.length) out.push(text.slice(last));
  return out;
}
