import { existsSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { inflateRawSync } from "node:zlib";
import { build, type Plugin } from "vite";
import { afterAll, describe, expect, it } from "vitest";
import { packSourceMap, serverSourceMaps, sourcePath } from "./source-maps.ts";

const DIGITS = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
const vlq = (value: number) => {
  let rest = value < 0 ? -2 * value + 1 : 2 * value;
  let text = "";
  do {
    const digit = rest % 32;
    rest = Math.floor(rest / 32);
    text += DIGITS[rest > 0 ? digit + 32 : digit];
  } while (rest > 0);
  return text;
};

/**
 * The map the server's tests read packed (`sourcemaps_test.go` states the same positions): 700 segments on the
 * first line, one every four columns, none on the second, and 600 on the third, every tenth without a source.
 */
const fixture = () => {
  let [source, line, column] = [0, 0, 0];
  const row = (count: number, bare: (index: number) => boolean) =>
    Array.from({ length: count }, (_, index) => {
      const step = vlq(index === 0 ? 0 : 4);
      if (bare(index)) return step;
      const next = [index % 3, index * 2, index % 7] as const;
      const text = step + vlq(next[0] - source) + vlq(next[1] - line) + vlq(next[2] - column);
      [source, line, column] = next;
      return text;
    }).join(",");
  return {
    sources: [
      "../../../../../apps/customers/frontend/src/pages/$customerId.tsx?tsr-split=component",
      "../../../../../node_modules/.bun/react-dom@19.3.1+0441/node_modules/react-dom/client.js",
      "\0rolldown/runtime.js",
    ],
    sourcesContent: ["const secret = 1"],
    names: ["Kari"],
    mappings: `${row(700, () => false)};;${row(600, (index) => index % 10 === 9)}`,
  };
};

const ASSETS = "/repo/apps/host/frontend/dist/assets";
const golden = resolve(import.meta.dirname, "../../server/internal/sourcemaps/testdata/app-Fix1.js.smap");

/** A packed map with its blocks inflated: what it says, whichever zlib wrote it. */
const contents = (packed: Buffer) => {
  const [blocks, sources] = [packed.readUInt32LE(4), packed.readUInt32LE(8)];
  const part = (at: number) =>
    packed.subarray(packed.readUInt32LE(at), packed.readUInt32LE(at) + packed.readUInt32LE(at + 4));
  return {
    magic: packed.toString("latin1", 0, 4),
    blocks: Array.from({ length: blocks }, (_, index) => [
      packed.readUInt32LE(12 + 16 * index),
      packed.readUInt32LE(16 + 16 * index),
      inflateRawSync(part(20 + 16 * index)).toString("hex"),
    ]),
    sources: Array.from({ length: sources }, (_, index) => part(12 + 16 * blocks + 8 * index).toString()),
  };
};

describe("packSourceMap", () => {
  it("writes what the server's tests read", () => {
    const packed = packSourceMap(fixture(), ASSETS, "/repo");
    // To change the layout: remove the file, run this once, and run the server's tests.
    if (!existsSync(golden)) writeFileSync(golden, packed);
    expect(contents(packed)).toEqual(contents(readFileSync(golden)));
  });

  it("holds the sources' paths, and none of their text or names", () => {
    const packed = packSourceMap(fixture(), ASSETS, "/repo");
    const { sources, blocks } = contents(packed);
    expect(sources).toEqual([
      "apps/customers/frontend/src/pages/$customerId.tsx",
      "node_modules/react-dom/client.js",
      "",
    ]);
    expect(blocks).toHaveLength(3);
    for (const text of ["secret", "Kari", "/repo", ".bun"]) expect(packed.includes(text)).toBe(false);
  });

  it("refuses mappings it cannot read, rather than pack wrong positions", () => {
    expect(() => packSourceMap({ sources: [], mappings: "AA!A" }, ASSETS, "/repo")).toThrow("mappings");
  });
});

it.each([
  ["../../src/routes/customers/index.tsx?tsr-split=component", "apps/host/frontend/src/routes/customers/index.tsx"],
  ["../../../../../packages/frontend-shell/src/app-config.ts", "packages/frontend-shell/src/app-config.ts"],
  ["/home/someone/elsewhere/secret.ts", ""],
  ["../../../../../../outside/packages/x.ts", ""],
  ["../../../../../.env", ""],
  ["virtual:module", ""],
  ["\0vite/preload-helper.js", ""],
])("names %j as %j", (source, path) => expect(sourcePath(source, ASSETS, "/repo")).toBe(path));

describe("serverSourceMaps", () => {
  const directory = mkdtempSync(join(tmpdir(), "source-maps-"));
  afterAll(() => rmSync(directory, { recursive: true, force: true }));

  const [out, maps] = [join(directory, "dist"), join(directory, "maps")];
  const buildProbe = (...before: Plugin[]) =>
    build({
      configFile: false,
      logLevel: "silent",
      publicDir: false,
      root: import.meta.dirname,
      plugins: [...before, serverSourceMaps({ directory: maps, root: resolve(import.meta.dirname, "../../..") })],
      build: {
        outDir: out,
        emptyOutDir: true,
        lib: { entry: "source-maps.ts", formats: ["es"], fileName: "probe" },
        rollupOptions: { external: /^node:/ },
      },
    });

  it("leaves no map in what is served, nor a word of one in a script", async () => {
    await buildProbe();
    const served = readdirSync(out, { recursive: true }).map(String);
    expect(served).toEqual(["probe.js"]);
    expect(readFileSync(join(out, "probe.js"), "utf8")).not.toContain("sourceMappingURL");
    expect(readdirSync(maps)).toEqual(["probe.js.smap"]);
  });

  it("fails the build when a script has no map", async () => {
    const losesMaps: Plugin = {
      name: "loses-maps",
      enforce: "post",
      generateBundle: { order: "post", handler: (_, bundle) => void delete bundle["probe.js.map"] },
    };
    await expect(buildProbe(losesMaps)).rejects.toThrow("probe.js has no source map");
  });
});
