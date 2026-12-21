import {tasks} from '../handles/tasks.mjs';
import {cases as passive} from '../passive/trial.mjs';
import {cases as views} from '../views/trial.mjs';
export const cases={small:tasks.small,large:tasks.large,rename:tasks.rename,labels:tasks.labels,units:passive.units,target:views.target};
export const image='sha256:1918328079cebdeddce496db62fc221f4c216796d80fde02c278e43e2753fc85';
export const tool={name:'shell',description:'Run /bin/sh in the project (Alpine: git, rg, jq, python3, node, go, sed, awk, diff, patch). No network. Working directory resets each call. Output capped at 8192 bytes.',inputSchema:{type:'object',properties:{command:{type:'string'}},required:['command'],additionalProperties:false}};
