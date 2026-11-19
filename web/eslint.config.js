import js from '@eslint/js'
import tseslint from 'typescript-eslint'
import pluginVue from 'eslint-plugin-vue'
import eslintConfigPrettier from 'eslint-config-prettier'
import globals from 'globals'

export default tseslint.config(
  // 忽略文件
  {
    ignores: ['dist/**', 'node_modules/**', '*.config.js', '*.config.ts']
  },

  // JavaScript 基础规则
  js.configs.recommended,

  // TypeScript 规则
  ...tseslint.configs.recommended,

  // Vue 规则
  ...pluginVue.configs['flat/recommended'],

  // 浏览器环境全局变量
  {
    languageOptions: {
      globals: {
        ...globals.browser,
        ...globals.es2020,
        __COMMIT_HASH__: 'readonly'
      }
    }
  },

  // Vue 文件的 TypeScript 解析器配置
  {
    files: ['**/*.vue'],
    languageOptions: {
      parserOptions: {
        parser: tseslint.parser
      }
    }
  },

  // 项目自定义规则
  {
    files: ['**/*.{ts,tsx,vue}'],
    rules: {
      // TypeScript 规则
      '@typescript-eslint/no-unused-vars': [
        'warn',
        {
          argsIgnorePattern: '^_',
          varsIgnorePattern: '^_'
        }
      ],
      '@typescript-eslint/no-explicit-any': 'warn',
      '@typescript-eslint/explicit-function-return-type': 'off',
      '@typescript-eslint/no-non-null-assertion': 'warn',

      // Vue 规则
      'vue/multi-word-component-names': 'off',
      'vue/no-v-html': 'warn',
      'vue/require-default-prop': 'off',
      'vue/html-self-closing': [
        'warn',
        {
          html: {
            void: 'always',
            normal: 'never',
            component: 'always'
          }
        }
      ],

      // 通用规则
      'no-console': ['warn', { allow: ['warn', 'error'] }],
      'no-debugger': 'warn',
      'prefer-const': 'warn',
      'no-var': 'error',
      'no-restricted-imports': [
        'error',
        {
          patterns: [
            {
              group: [
                '@/api',
                '@/api/*',
                '@/types',
                '@/lib/utils',
                '@/utils/schema',
                '@/utils/modelIcons'
              ],
              message: '请使用 @/shared/* 或 @/features/* 路径，避免回退到兼容层。'
            }
          ]
        }
      ]
    }
  },

  // feature 层依赖方向约束：feature -> shared（禁止反向依赖应用壳层）
  {
    files: ['src/features/**/*.{ts,tsx,vue}'],
    rules: {
      'no-restricted-imports': [
        'error',
        {
          patterns: [
            {
              group: [
                '@/api',
                '@/api/*',
                '@/types',
                '@/lib/utils',
                '@/utils/schema',
                '@/utils/modelIcons'
              ],
              message: '请使用 @/shared/* 或 @/features/* 路径，避免回退到兼容层。'
            },
            {
              group: [
                '@/composables',
                '@/composables/*',
                '@/components',
                '@/components/*',
                '@/layout',
                '@/layout/*',
                '@/router',
                '@/router/*',
                '@/App.vue',
                '@/main'
              ],
              message: 'feature 层只能依赖自身或 shared 层，不能反向依赖应用壳层。'
            }
          ]
        }
      ]
    }
  },

  // Prettier 兼容（必须放在最后）
  eslintConfigPrettier
)
