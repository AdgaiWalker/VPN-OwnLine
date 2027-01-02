import { configure } from "@testing-library/preact";

// Prevent wall-clock flakes on dynamic import() lazy chunks under concurrent CI CPU load.
configure({ asyncUtilTimeout: 5000 });
