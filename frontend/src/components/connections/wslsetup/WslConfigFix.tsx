import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Loader2 } from "lucide-react";
import { toast } from "sonner";
import { ConnectionService } from "@bindings/services";
import { Button } from "@/components/ui/button";
import { errorMessage } from "@/lib/errors";

/**
 * The offer to add the missing settings to an existing .wslconfig. Nothing is written until the exact
 * change has been shown and confirmed; the file as it was is kept next to it.
 */
export function WslConfigFix({ onApplied }: { onApplied: () => void }) {
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const fix = useQuery({ queryKey: ["wsl-config-fix"], queryFn: () => ConnectionService.WSLConfigFix(), enabled: open, retry: false, staleTime: 0 });
  const f = fix.data;
  const changes = f?.changes ?? [];

  const apply = async () => {
    setBusy(true);
    setError(null);
    try {
      const done = await ConnectionService.ApplyWSLConfigFix();
      toast.success(".wslconfig changed", { description: `It applies the next time WSL starts. The old file is at ${done.backup}.` });
      setOpen(false);
      onApplied();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  };

  if (!open) {
    return (
      <Button variant="outline" size="xs" className="mt-2" onClick={() => setOpen(true)}>
        Show the change Docklet can make…
      </Button>
    );
  }
  return (
    <div className="mt-2 space-y-2 rounded-md border bg-muted/40 p-3 text-xs">
      {fix.isLoading && <Loader2 className="size-4 animate-spin text-muted-foreground" />}
      {fix.error && <p role="alert" className="break-words text-destructive">{errorMessage(fix.error)}</p>}
      {f && changes.length === 0 && <p className="text-muted-foreground">The file already has both settings.</p>}
      {f && changes.length > 0 && (
        <>
          <p className="font-medium">Docklet would set these lines in {f.path}:</p>
          <ul className="space-y-0.5 font-mono text-[11px]">
            {changes.map((c) => (
              <li key={c}>{c}</li>
            ))}
          </ul>
          <p className="text-muted-foreground">The whole file afterwards (everything else is kept):</p>
          <pre aria-label="File after the change" className="max-h-40 overflow-auto rounded bg-background/60 p-2 font-mono text-[11px] whitespace-pre-wrap">{f.after}</pre>
          <p className="text-muted-foreground">
            The file as it is now is saved to <span className="break-all">{f.backup}</span> first. WSL reads the file when it starts, so the change applies after the
            next <code className="font-mono">wsl --shutdown</code> or restart. Docklet does not restart WSL.
          </p>
        </>
      )}
      {error && <p role="alert" className="break-words text-destructive">{error}</p>}
      <div className="flex justify-end gap-2">
        <Button variant="ghost" size="xs" onClick={() => setOpen(false)}>
          Cancel
        </Button>
        {changes.length > 0 && (
          <Button size="xs" onClick={apply} disabled={busy}>
            {busy && <Loader2 className="animate-spin" />}
            Change .wslconfig
          </Button>
        )}
      </div>
    </div>
  );
}
