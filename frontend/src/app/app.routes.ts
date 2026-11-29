import { Routes } from '@angular/router';
import { adminGuard, authGuard } from './api';
import { Dashboard } from './dashboard/dashboard';
import { Login } from './login/login';
import { ProcessList } from './processes/process-list';
import { RunList } from './runs/run-list';
import { RunView } from './runs/run-view';
import { Secrets } from './secrets/secrets';
import { Settings } from './settings/settings';
import { Users } from './users/users';

export const routes: Routes = [
  { path: 'login', component: Login },
  {
    path: '',
    canActivate: [authGuard],
    children: [
      { path: '', component: Dashboard },
      { path: 'processes', component: ProcessList },
      // Lazy: bpmn-js is most of the bundle.
      {
        path: 'processes/:id',
        loadComponent: () => import('./editor/editor').then((m) => m.Editor),
      },
      { path: 'processes/:id/runs', component: RunList },
      { path: 'runs', component: RunList },
      { path: 'runs/:id', component: RunView },
      { path: 'help', loadComponent: () => import('./help/help').then((m) => m.Help) },
      { path: 'users', component: Users, canActivate: [adminGuard] },
      { path: 'secrets', component: Secrets, canActivate: [adminGuard] },
      { path: 'settings', component: Settings, canActivate: [adminGuard] },
    ],
  },
  { path: '**', redirectTo: '' },
];
