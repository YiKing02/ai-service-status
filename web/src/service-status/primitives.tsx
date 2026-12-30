import type { ComponentProps } from 'react'
import { clsx, type ClassValue } from 'clsx'
import { twMerge } from 'tailwind-merge'

export function cn(...classes: ClassValue[]) {
  return twMerge(clsx(classes))
}

export function Button({ variant: _variant, size: _size, className, ...props }:
  ComponentProps<'button'> & { variant?: 'outline'; size?: 'sm' }) {
  return <button type='button' className={cn('inline-flex items-center justify-center cursor-pointer disabled:opacity-50 disabled:cursor-not-allowed', className)} {...props} />
}

export function Skeleton({ className, ...props }: ComponentProps<'div'>) {
  return <div className={cn('animate-pulse rounded-md bg-slate-200 dark:bg-slate-800', className)} {...props} />
}
