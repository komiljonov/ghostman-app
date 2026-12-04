import { GHOST_MARK_PATH } from "../iconPaths";

interface Props {
  size: number;
  class?: string;
  label?: string; // set when the mark stands alone for the name (else decorative)
}

// The Ghostman mark (a ghost with two eyes), filled with currentColor so it
// follows the theme. Path data lives with the other icon shapes (iconPaths.ts).
export default function BrandMark(props: Props) {
  return (
    <svg class={`brand-mark ${props.class ?? ""}`} width={props.size} height={props.size} viewBox="0 0 64 64"
      role={props.label ? "img" : undefined} aria-label={props.label} aria-hidden={props.label ? undefined : "true"}>
      <path fill="currentColor" fill-rule="evenodd" d={GHOST_MARK_PATH} />
    </svg>
  );
}
