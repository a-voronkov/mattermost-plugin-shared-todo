module.exports = {
    clearMocks: true,
    testEnvironment: 'jsdom',
    moduleNameMapper: {
        '\\.(css|scss)$': '<rootDir>/test/styleMock.cjs',
    },
    setupFilesAfterEnv: ['<rootDir>/test/setup.ts'],
    testMatch: ['<rootDir>/src/**/*.test.ts', '<rootDir>/src/**/*.test.tsx'],
    transform: {
        '^.+\\.(ts|tsx)$': 'babel-jest',
    },
};
