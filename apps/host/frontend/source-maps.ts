import { mkdirSync, rmSync, writeFileSync } from "node:fs";
import { posix, relative, resolve, sep } from "node:path";
import { deflateRawSync } from "node:zlib";
import type { Plugin } from "vite";

/**
 * Source maps for the server alone (Kubernetes readiness KR30). The server embeds them and maps the stacks the
 * browser reports (`apps/server/internal/sourcemaps`); nothing serves them, so they never reach `dist`.
 *
 * A packed map holds positions and file names, not the sources. Its layout, little endian:
 *
 *   "VSM1", u32 blocks, u32 sources
 *   blocks × { u32 line, u32 column of its first segment, u32 offset, u32 length }
 *   sources × { u32 offset, u32 length }
 *   the source paths, then the blocks, each offset counted from the start of the file
 *
 * A block is raw DEFLATE of up to 512 segments, each five varints against the one before it (the first against
 * zeros): generated line; generated column, from zero on a new line; and, zigzag encoded, source, line, column.
 * Source 0 is a segment without one. So a lookup reads the index and one block, whatever the size of the map.
 */
const SEGMENTS_PER_BLOCK = 512;

const BASE64 = new Map(
  [..."ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"].map((character, value) => [character, value]),
);

type Segment = { line: number; column: number; source: number; sourceLine: number; sourceColumn: number };

/** The segments of a version 3 map's `mappings`, in order; `source` counts from 1, and 0 is none. */
const decodeMappings = (mappings: string): Segment[] => {
  const segments: Segment[] = [];
  let [source, sourceLine, sourceColumn] = [0, 0, 0];
  for (const [line, text] of mappings.split(";").entries()) {
    let column = 0;
    for (const encoded of text ? text.split(",") : []) {
      const fields: number[] = [];
      let [value, shift] = [0, 0];
      for (const character of encoded) {
        const digit = BASE64.get(character);
        if (digit === undefined) throw new Error(`source map: ${JSON.stringify(character)} in the mappings`);
        value += (digit & 31) << shift;
        shift += 5;
        if (digit & 32) continue;
        fields.push(value & 1 ? -(value >>> 1) : value >>> 1);
        [value, shift] = [0, 0];
      }
      column += fields[0] ?? 0;
      if (fields.length < 4) {
        segments.push({ line, column, source: 0, sourceLine: 0, sourceColumn: 0 });
        continue;
      }
      source += fields[1] ?? 0;
      sourceLine += fields[2] ?? 0;
      sourceColumn += fields[3] ?? 0;
      segments.push({ line, column, source: source + 1, sourceLine, sourceColumn });
    }
  }
  return segments;
};

/**
 * A source's path from the repository's root, never this machine's: `apps/…`, `packages/…`, or `node_modules/…`
 * without the package store in between. "" is a source that is no file of ours to name (a bundler's own module);
 * its frames stay as they are.
 */
export const sourcePath = (source: string, mapDirectory: string, root: string): string => {
  const file = source.replace(/\?.*$/, "");
  if (/^[a-z]+:|\0/i.test(file)) return "";
  const path = relative(root, resolve(mapDirectory, file)).split(sep).join("/");
  const dependency = path.lastIndexOf("node_modules/");
  const named = dependency > 0 ? path.slice(dependency) : path;
  return /^(?:apps|packages|node_modules)\/[\w@.$+/-]{1,200}$/.test(named) && !named.includes("..") ? named : "";
};

export type SourceMap = { mappings: string; sources: (string | null)[] };

export const packSourceMap = (map: SourceMap, mapDirectory: string, root: string): Buffer => {
  const paths = map.sources.map((source) => Buffer.from(source ? sourcePath(source, mapDirectory, root) : ""));
  const segments = decodeMappings(map.mappings);
  const blocks: { first: Segment; data: Buffer }[] = [];
  for (let start = 0; start < segments.length; start += SEGMENTS_PER_BLOCK) {
    const block = segments.slice(start, start + SEGMENTS_PER_BLOCK);
    const bytes: number[] = [];
    const varint = (value: number) => {
      let rest = value;
      for (; rest > 127; rest = Math.floor(rest / 128)) bytes.push((rest % 128) | 128);
      bytes.push(rest);
    };
    const zigzag = (value: number) => varint(value < 0 ? -2 * value - 1 : 2 * value);
    let before: Segment = { line: 0, column: 0, source: 0, sourceLine: 0, sourceColumn: 0 };
    for (const segment of block) {
      varint(segment.line - before.line);
      varint(segment.line === before.line ? segment.column - before.column : segment.column);
      zigzag(segment.source - before.source);
      zigzag(segment.sourceLine - before.sourceLine);
      zigzag(segment.sourceColumn - before.sourceColumn);
      before = segment;
    }
    blocks.push({ first: block[0] as Segment, data: deflateRawSync(Buffer.from(bytes), { level: 9 }) });
  }

  const header = Buffer.alloc(12 + 16 * blocks.length + 8 * paths.length);
  header.write("VSM1");
  header.writeUInt32LE(blocks.length, 4);
  header.writeUInt32LE(paths.length, 8);
  let offset = header.length;
  for (const [index, path] of paths.entries()) {
    header.writeUInt32LE(offset, 12 + 16 * blocks.length + 8 * index);
    header.writeUInt32LE(path.length, 16 + 16 * blocks.length + 8 * index);
    offset += path.length;
  }
  for (const [index, { first, data }] of blocks.entries()) {
    header.writeUInt32LE(first.line, 12 + 16 * index);
    header.writeUInt32LE(first.column, 16 + 16 * index);
    header.writeUInt32LE(offset, 20 + 16 * index);
    header.writeUInt32LE(data.length, 24 + 16 * index);
    offset += data.length;
  }
  return Buffer.concat([header, ...paths, ...blocks.map(({ data }) => data)]);
};

/**
 * Takes every source map out of the bundle before it is written and packs it into `directory`, named after its
 * script: `index-BfQ1.js` has `index-BfQ1.js.smap`. A script without a map fails the build: its stacks would stay
 * minified, and nobody would notice before they were needed.
 */
export const serverSourceMaps = ({ directory, root }: { directory: string; root: string }): Plugin => ({
  name: "vantigo:server-source-maps",
  apply: "build",
  enforce: "post",
  config: () => ({ build: { sourcemap: "hidden" } }),
  generateBundle: {
    order: "post", // once Vite has written the preloads, and their maps, into the scripts
    handler(options, bundle) {
      rmSync(directory, { recursive: true, force: true });
      mkdirSync(directory, { recursive: true });
      for (const [name, file] of Object.entries(bundle)) {
        if (file.type === "chunk" && !bundle[`${name}.map`]) this.error(`${name} has no source map`);
      }
      for (const [name, file] of Object.entries(bundle)) {
        if (!name.endsWith(".map")) continue;
        delete bundle[name];
        if (!name.endsWith(".js.map") || file.type !== "asset") continue;
        const map = JSON.parse(Buffer.from(file.source).toString()) as SourceMap;
        const from = resolve(options.dir ?? "dist", posix.dirname(name));
        const script = posix.basename(name, ".map");
        writeFileSync(resolve(directory, `${script}.smap`), packSourceMap(map, from, root));
      }
    },
  },
});
