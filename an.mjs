import { build } from "vite"; import react from "@vitejs/plugin-react"; import { writeFileSync } from "node:fs";
const ui = process.argv[2], out = process.argv[3];
const dump = { name: "dump", generateBundle(_, bundle) { const r = {}; for (const [f, c] of Object.entries(bundle)) if (c.type === "chunk") r[f] = { isEntry: c.isEntry, imports: c.imports, dyn: c.dynamicImports, size: c.code.length, modules: Object.fromEntries(Object.entries(c.modules).map(([k, v]) => [k.replace(ui, "").replace(/.*node_modules\//, "nm/"), v.renderedLength])) }; writeFileSync(out + "/chunks.json", JSON.stringify(r)); } };
await build({ configFile: false, root: ui, plugins: [react(), dump], build: { outDir: out + "/dist", emptyOutDir: true }, logLevel: "error" });
