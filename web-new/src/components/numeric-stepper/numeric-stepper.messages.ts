export type NumericStepperMessages = {
  decreaseLabel: (label: string) => string;
  increaseLabel: (label: string) => string;
  atMinimum: (min: number) => string;
  atMaximum: (max: number) => string;
  invalidNumber: (min: number, max: number) => string;
};

export const numericStepperMessages: NumericStepperMessages = {
  decreaseLabel: (label) => `Decrease ${label}`,
  increaseLabel: (label) => `Increase ${label}`,
  atMinimum: (min) => `Minimum is ${min}`,
  atMaximum: (max) => `Maximum is ${max}`,
  invalidNumber: (min, max) => `Enter a whole number from ${min} to ${max}.`,
};
