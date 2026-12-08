import { Column, CreateDateColumn, Entity, OneToMany, PrimaryGeneratedColumn } from 'typeorm'
import { Order } from './order.entity'

@Entity('users')
export class User {
  @PrimaryGeneratedColumn('uuid')
  id: string

  @Column({ name: 'display_name', nullable: true })
  displayName: string

  @Column('varchar', { length: 200 })
  email: string

  @CreateDateColumn()
  createdAt: Date

  @OneToMany(() => Order, (o) => o.user)
  orders: Order[]
}
