// Runs a saved workflow file through the app's own code: what a price check would accept.
// Usage, from the app folder: pnpm exec tsx <this file> <workflow.json> [<file-with-library-urls.json>]
import { readFileSync } from "node:fs";
import { resolve } from "node:path";

type Node = { id: string; type?: string; data: Record<string, unknown> };

const app = async (file: string) => import(resolve("src/lib", file));

async function main() {
  const [{ planBatch, batchQuote }, { urlToKey }, { parseMediaRef }] = await Promise.all(
    ["workflow/batch-plan.ts", "storage/keys.ts", "media/parse-ref.ts"].map(app),
  );
  const { nodes, edges } = JSON.parse(readFileSync(process.argv[2]!, "utf8"));
  const inLibrary: string[] | null = process.argv[3] ? JSON.parse(readFileSync(process.argv[3], "utf8")) : null;
  // The server's checkRef (lib/batches/shared.ts) needs the database, so this keeps its address rule.
  // planBatch alone lets a library key or a local path through.
  for (const n of nodes as Node[]) {
    const holdsFile = ["file", "imageInput", "video"].includes(n.type ?? "");
    for (const url of [...(holdsFile ? [n.data.imageUrl, n.data.videoUrl] : []), n.data.voiceSampleUrl]) {
      if (typeof url !== "string" || !url) continue;
      if (!(urlToKey(url) || parseMediaRef(url)) || (inLibrary && !inLibrary.includes(url)))
        throw new Error("A file is unavailable. Replace it before running.");
    }
  }
  const plan = planBatch({ nodes, edges });
  const types = plan.tasks.map((t: { nodeId: string }) => (nodes as Node[]).find((n) => n.id === t.nodeId)!.type);
  console.log(JSON.stringify({ ok: true, rows: plan.rows.length, steps: types, cents: batchQuote(plan).cents }));
}

main().catch((e: Error) => console.log(JSON.stringify({ ok: false, error: e.message })));
