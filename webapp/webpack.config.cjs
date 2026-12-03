const path = require('path');
const webpack = require('webpack');
const manifest = require('../plugin.json');

const isMM11 = process.env.MM_TARGET === 'mm11';
const externals = {
    react: 'React',
    'react-dom': 'ReactDOM',
    'react-dom/client': 'ReactDOM',
    redux: 'Redux',
    'react-redux': 'ReactRedux',
};

if (!isMM11) {
    externals['react/jsx-runtime'] = 'ReactJSXRuntime';
    externals['react/jsx-dev-runtime'] = 'ReactJSXDevRuntime';
}

module.exports = {
    entry: './src/index.tsx',
    output: {
        path: path.resolve(__dirname, 'dist'),
        filename: 'main.js',
    },
    devtool: process.env.NODE_ENV === 'development' ? 'source-map' : false,
    externals,
    module: {
        rules: [
            {
                test: /\.tsx?$/,
                exclude: /node_modules/,
                use: 'babel-loader',
            },
            {
                test: /\.s?css$/,
                use: ['style-loader', 'css-loader', 'sass-loader'],
            },
        ],
    },
    plugins: [
        new webpack.DefinePlugin({
            __PLUGIN_ID__: JSON.stringify(manifest.id),
            __PLUGIN_VERSION__: JSON.stringify(manifest.version),
        }),
    ],
    resolve: {extensions: ['.ts', '.tsx', '.js']},
};
