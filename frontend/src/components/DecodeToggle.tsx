import { responseDecode, setResponseDecode } from "../uiPrefs";

interface Props {
  // Whether it applies here, and the tooltip (the reason when it doesn't): jsonEscapes.decodeAvailability.
  available: { enabled: boolean; title: string };
  slot?: boolean; // in a toolbar with fixed slots (the live pane, Examples)
}

// "Decode \u" next to Wrap in every response body toolbar: one global preference (ui_response_decode).
export default function DecodeToggle(props: Props) {
  return (
    <label classList={{ "choice small": true, "toolbar-slot": !!props.slot, disabled: !props.available.enabled }}
      title={props.available.title}>
      <input type="checkbox" checked={responseDecode()} disabled={!props.available.enabled}
        onChange={(e) => setResponseDecode(e.currentTarget.checked)} />
      Decode \u
    </label>
  );
}
