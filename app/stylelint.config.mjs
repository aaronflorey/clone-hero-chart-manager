export default {
  extends: ["stylelint-config-standard"],
  reportInvalidScopeDisables: true,
  reportNeedlessDisables: true,
  rules: {
    // The classes are named block__element--modifier.
    "selector-class-pattern": null,
  },
};
