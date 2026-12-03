const isMM11 = process.env.MM_TARGET === 'mm11';

module.exports = {
    presets: [
        ['@babel/preset-env', {targets: {chrome: '109'}}],
        ['@babel/preset-react', {runtime: isMM11 ? 'classic' : 'automatic'}],
        '@babel/preset-typescript',
    ],
};
