import js from '@eslint/js';
import hooks from 'eslint-plugin-react-hooks';
import tseslint from 'typescript-eslint';

export default tseslint.config(
  { ignores: ['dist', 'playwright-report', 'test-results'] },
  js.configs.recommended,
  ...tseslint.configs.strict,
  // RTK Query uses void for endpoints without arguments.
  { rules: { '@typescript-eslint/no-invalid-void-type': 'off' } },
  { plugins: { 'react-hooks': hooks }, rules: hooks.configs.recommended.rules },
);
