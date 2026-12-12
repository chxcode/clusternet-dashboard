import { expect, it } from 'vitest';
import { formatQuantity, summarizeResources } from './quantities';

it('distinguishes millicores, millibytes and binary memory', () => {
  expect(formatQuantity('cpu','11800m')).toBe('11.8 核');
  expect(formatQuantity('memory','32545284Ki')).toBe('33.33 GB');
  expect(formatQuantity('memory','29297448222720m')).toBe('29.30 GB');
  expect(formatQuantity('memory','1e12')).toBe('1.00 TB');
  expect(formatQuantity('pods',undefined)).toBe('未上报');
  for (const value of ['bogus', '10kb', '-3', '1e999999999', '']) expect(formatQuantity('cpu', value)).toBe('未上报');
});
it('aggregates before rounding, counts offline and explicit zero once, preserves independent coverage', () => {
  const a = {name:'site', namespace:'one', online:true, status:'True', evidence:{capacity:{cpu:'1m', memory:'4M'}, allocatable:{cpu:'0'}}};
  const b = {...a,namespace:'two',online:false,evidence:{capacity:{cpu:'2000000n',memory:'4M'}}};
  const summary = summarizeResources([a,b,a]);
  expect(summary.total).toBe(2);
  expect(summary.cpu.capacity).toEqual({value:'0.003 核',count:2});
  expect(summary.memory.capacity).toEqual({value:'8.00 MB',count:2});
  expect(summary.cpu.allocatable).toEqual({value:'0 核',count:1});
  expect(summary.memory.allocatable).toEqual({value:'未上报',count:0});
});
