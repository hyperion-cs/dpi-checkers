import { createApp } from 'vue';
import { createRouter, createWebHistory } from 'vue-router';
import App from './app/App.vue';
import ChecksView from './app/checks/ChecksView.vue';
import RunView from './app/results/RunView.vue';
import ServerView from './app/server/ServerView.vue';
import routes from '../routes.json' with { type: 'json' };
import './app/app.css';

const paths = routes.pages;

const router = createRouter({
  history: createWebHistory(import.meta.env.BASE_URL),
  routes: [
    { path: paths.checks, name: 'checks', component: ChecksView },
    { path: paths.run, name: 'run', component: RunView },
    { path: paths.report, name: 'report', component: RunView },
    { path: paths.server, name: 'server', component: ServerView },
    { path: '/:pathMatch(.*)*', redirect: { name: 'checks' } },
  ],
});

const app = createApp(App);
app.use(router);
await router.isReady();
app.mount('#app');
