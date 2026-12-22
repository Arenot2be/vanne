// Copyright (C) 2026 Les auteurs de Vanne
// SPDX-License-Identifier: GPL-3.0-only

// Faux WinDivert.dll pour les tests : mêmes structures (en-tête officiel), files en mémoire.
#define WINDIVERTEXPORT __declspec(dllexport)
#include "windivert.h"
#include <string.h>
typedef struct { WINDIVERT_ADDRESS a; UINT len; UINT8 data[2000]; } item;
typedef struct { int layer; UINT64 flags; int down; item q[600]; int n; } fh;
static fh H[64]; static int nh; static item sent[4096]; static int ns; static CRITICAL_SECTION cs; static int init;
static void lock(void){ if(!init){InitializeCriticalSection(&cs);init=1;} EnterCriticalSection(&cs);} 
#define U LeaveCriticalSection(&cs)
HANDLE WinDivertOpen(const char*f,WINDIVERT_LAYER l,INT16 p,UINT64 fl){ lock(); fh*h=&H[nh++]; memset(h,0,sizeof*h); h->layer=l; h->flags=fl; U; return (HANDLE)h; }
// Pousse un paquet/événement sur la dernière poignée ouverte de cette couche.
__declspec(dllexport) int FakePush(int layer,const void*d,UINT n,const WINDIVERT_ADDRESS*a){ lock(); int r=0; for(int i=nh-1;i>=0;i--) if(H[i].layer==layer){ if(!H[i].down&&H[i].n<600){item*t=&H[i].q[H[i].n++]; t->a=*a; t->len=n; if(n)memcpy(t->data,d,n); r=1;} break;} U; return r; }
__declspec(dllexport) void FakeFlow(WINDIVERT_ADDRESS*a,int layer,int ev,UINT32 pid,const UINT32*l,UINT16 lp,const UINT32*r,UINT16 rp,int proto){ memset(a,0,sizeof*a); a->Layer=layer; a->Event=ev; a->Flow.ProcessId=pid; memcpy(a->Flow.LocalAddr,l,16); memcpy(a->Flow.RemoteAddr,r,16); a->Flow.LocalPort=lp; a->Flow.RemotePort=rp; a->Flow.Protocol=proto; }
__declspec(dllexport) void FakeNet(WINDIVERT_ADDRESS*a,int out,int ifidx){ memset(a,0,sizeof*a); a->Outbound=out; a->Network.IfIdx=ifidx; }
__declspec(dllexport) int FakeSent(int i,void*d,UINT*n,UINT*out,UINT*ifidx,UINT*ck){ lock(); int r=i<ns; if(r){*n=sent[i].len; memcpy(d,sent[i].data,*n); *out=sent[i].a.Outbound; *ifidx=sent[i].a.Network.IfIdx; *ck=sent[i].a.IPChecksum&&sent[i].a.TCPChecksum;} U; return r; }
__declspec(dllexport) int FakeFlags(void){ lock(); int r=-1; for(int i=nh-1;i>=0;i--) if(H[i].layer==0){r=(int)H[i].flags|(H[i].down<<8);break;} U; return r; }
BOOL WinDivertRecvEx(HANDLE hh,VOID*p,UINT pl,UINT*rl,UINT64 fl,WINDIVERT_ADDRESS*a,UINT*al,LPOVERLAPPED o){ fh*h=hh; for(;;){ lock(); if(h->n){ UINT i=0,off=0,mx=*al/sizeof*a; for(;(int)i<h->n&&i<mx;i++){ if(off+h->q[i].len>pl)break; memcpy((UINT8*)p+off,h->q[i].data,h->q[i].len); off+=h->q[i].len; a[i]=h->q[i].a; if(h->layer)  {i++;break;} } memmove(h->q,h->q+i,(h->n-i)*sizeof(item)); h->n-=i; *rl=off; *al=i*sizeof*a; U; return TRUE;} if(h->down){U; SetLastError(ERROR_NO_DATA); return FALSE;} U; Sleep(1);} }
BOOL WinDivertSendEx(HANDLE hh,const VOID*p,UINT pl,UINT*sl,UINT64 fl,const WINDIVERT_ADDRESS*a,UINT al,LPOVERLAPPED o){ const UINT8*b=p; lock(); for(UINT i=0;i<al/sizeof*a;i++){ UINT n=(b[0]>>4)==4?(b[2]<<8|b[3]):40+(b[4]<<8|b[5]); sent[ns].a=a[i]; sent[ns].len=n; memcpy(sent[ns++].data,b,n); b+=n; } int ok=b==(const UINT8*)p+pl; U; if(!ok)SetLastError(87); return ok; }
BOOL WinDivertShutdown(HANDLE h,WINDIVERT_SHUTDOWN s){ lock(); ((fh*)h)->down=1; U; return TRUE; }
BOOL WinDivertClose(HANDLE h){ return TRUE; }
BOOL WinDivertSetParam(HANDLE h,WINDIVERT_PARAM p,UINT64 v){ return p<=2; }
