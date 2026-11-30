// Renderer entry point: loads styles and starts the app. The renderer never makes network requests itself.
import './platform/wails-bridge'; // Go shell only; must run before the app reads window.geneExplorer
import './styles/tokens.css';
import './styles/base.css';
import './styles/library.css';
import { startApp } from './ui/app';

const root = document.getElementById('app');
if (root) void startApp(root);
