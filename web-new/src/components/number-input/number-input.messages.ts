export type NumberInputMessages = {
  notANumber: string;
  outOfRange: (range: { min?: number; max?: number }) => string;
  decreaseLabel: (name: string) => string;
  increaseLabel: (name: string) => string;
};

export const numberInputMessages: NumberInputMessages = {
  notANumber: "Enter digits only",
  outOfRange: ({ min, max }) =>
    min !== undefined && max !== undefined
      ? `Enter a number from ${min} to ${max}`
      : min !== undefined
        ? `Enter a number of at least ${min}`
        : `Enter a number of at most ${max}`,
  decreaseLabel: (name) => `Decrease ${name}`,
  increaseLabel: (name) => `Increase ${name}`,
};
