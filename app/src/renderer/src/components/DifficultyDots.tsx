import { useStore } from "../store";
import { MAX_DIFFICULTY } from "../utils";

/**
 * Tlačítka přesné obtížnosti (1–6). Klik na N nastaví PŘESNOU obtížnost N
 * (min=max=N), klik na už vybrané N filtr zruší (rozsah 0–6).
 */
export function DifficultyDots(): JSX.Element {
  const diffMin = useStore((s) => s.diffMin);
  const diffMax = useStore((s) => s.diffMax);
  const setDiffRange = useStore((s) => s.setDiffRange);
  const exact = diffMin === diffMax ? diffMin : null;

  return (
    <span className="diffdots">
      {Array.from({ length: MAX_DIFFICULTY }, (_, i) => i + 1).map((n) => (
        <button
          key={n}
          type="button"
          className={`ddot ${n === exact ? "ddot--on" : ""}`}
          aria-pressed={n === exact}
          title={`Exact intensity ${n}`}
          onClick={() => {
            if (n === exact) {
              setDiffRange(0, MAX_DIFFICULTY);
            } else {
              setDiffRange(n, n);
            }
          }}
        >
          {n}
        </button>
      ))}
    </span>
  );
}
