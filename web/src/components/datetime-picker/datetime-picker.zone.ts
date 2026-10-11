import { useMemo } from "react";

import { useControllableState } from "@/hooks";

import type { DateTimePickerMessages } from "./datetime-picker.types";

import {
  UTC_ZONE,
  fromWall,
  resolveZone,
  toWall,
  zoneShortName,
} from "./datetime-picker.time";
import type { DateTimePickerProps } from "./datetime-picker.types";
import { LOCAL_ZONE } from "./datetime-picker.time";

/** The zone state of a picker and the two crossings between an instant and the zone's wall clock. */
export function useZone(
  props: Pick<
    DateTimePickerProps,
    "timeZone" | "defaultTimeZone" | "onTimeZoneChange"
  >,
) {
  const [zone, setZone] = useControllableState<string>({
    value: props.timeZone,
    defaultValue: props.defaultTimeZone,
    fallback: UTC_ZONE,
    onChange: props.onTimeZoneChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing name in a console warning
    name: "DateTimePicker timeZone",
  });
  const iana = useMemo(() => resolveZone(zone), [zone]);
  return useMemo(
    () => ({
      zone,
      iana,
      setZone,
      /** An instant to the zone's wall clock (identity for UTC). */
      wall: (instant: number) => toWall(instant, iana),
      /** A wall clock in the zone back to an instant. */
      unwall: (wall: number) => fromWall(wall, iana),
      /** "UTC", "PST", "GMT+13", at an instant (the offset can change with daylight saving). */
      label: (instant: number) => zoneShortName(instant, iana),
    }),
    [zone, iana, setZone],
  );
}

export type Zone = ReturnType<typeof useZone>;

/** The name a zone control shows and announces: "UTC", "Local (Pacific/Auckland)" or the IANA name. */
export function zoneName(
  zone: string,
  messages: Pick<DateTimePickerMessages, "zoneUtc" | "zoneLocal">,
): string {
  if (zone === UTC_ZONE) return messages.zoneUtc;
  if (zone === LOCAL_ZONE) return messages.zoneLocal(resolveZone(zone));
  return zone;
}
