import { createContext, useContext } from "react";

export const SecretScope = createContext(false);

export const useInSecretScope = () => useContext(SecretScope);
