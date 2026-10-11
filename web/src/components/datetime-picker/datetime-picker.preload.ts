// The calendar and the date library behind it are most of the picker's code, and only an open picker shows them, so
// they load apart from the page that holds the picker.
export const loadCalendar = () => import("./datetime-picker.calendar");

/** Starts loading the calendar's code, so a picker the person opens soon after the page appears has it ready. */
export function preloadCalendar() {
  void loadCalendar();
}
